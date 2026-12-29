// Droid Beacon for the M5Stack Cardputer Zero (Raspberry Pi CM0, Linux).
//
// Broadcasts the BLE location beacons used at Star Wars: Galaxy's Edge
// (manufacturer ID 0x0183) and scans/records advertisements to discover new
// ones. Pure Go: raw HCI sockets for BLE (through a helper service), the Linux
// framebuffer for the ST7789V display and evdev for the keyboard.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"droidbeacon/internal/app"
	"droidbeacon/internal/display"
	"droidbeacon/internal/gfx"
	"droidbeacon/internal/ghost"
	"droidbeacon/internal/helper"
	"droidbeacon/internal/input"
	"droidbeacon/internal/radio"
)

var version = "0.3.0"

type config struct {
	radio   string
	hci     int
	channel string
	display string
	fb      string
	rotate  int
	input   string
	kbd     string
	keymap  string
	logDir  string
	pngDir  string
	pngScl  int
	noSplsh bool
	scanner bool
	probe   bool
	ver     bool
}

func parseFlags() config {
	var c config
	// Store guideline: per-app files live in $HOME/.config/<App>/.
	base, err := os.UserConfigDir()
	if err != nil {
		base = os.TempDir()
	}
	flag.StringVar(&c.radio, "radio", "auto", "radio backend: auto (helper if installed, else hci) | helper (the droid-beacon-helper service) | hci (direct; needs capabilities) | sim (fake radio for UI development)")
	flag.IntVar(&c.hci, "hci", 0, "Bluetooth controller number (hciN)")
	flag.StringVar(&c.channel, "hci-channel", "auto", "HCI channel: auto (user, else raw) | user (exclusive; takes the controller from bluetoothd while running) | raw (shared; command results can be confused with other senders')")
	flag.StringVar(&c.display, "display", "fb", "display backend: fb | png")
	flag.StringVar(&c.fb, "fb", "", "framebuffer device (default: $LV_LINUX_FBDEV_DEVICE, then /dev/fb_lcd)")
	flag.IntVar(&c.rotate, "rotate", -1, "rotate UI onto the framebuffer: 0|90|180|270 (default: auto)")
	flag.StringVar(&c.input, "input", "auto", "key source: auto | evdev | stdin")
	flag.StringVar(&c.kbd, "kbd", "", "keyboard evdev device (default: $LV_LINUX_KEYBOARD_DEVICE, then the built-in keyboard)")
	flag.StringVar(&c.keymap, "keymap", "", "key overrides, e.g. up=103,down=108,back=14 (see -probe-keys)")
	flag.StringVar(&c.logDir, "logdir", filepath.Join(base, "DroidBeacon", "logs"), "directory for ble_scan_NNN.csv logs")
	flag.StringVar(&c.pngDir, "png-dir", "/tmp/droid-beacon", "output directory for -display png")
	flag.IntVar(&c.pngScl, "png-scale", 2, "PNG enlargement factor")
	flag.BoolVar(&c.scanner, "enable-scanner", false, "enable the experimental BLE scanner (not yet tested on real beacons)")
	flag.BoolVar(&c.noSplsh, "no-splash", false, "skip the splash screen")
	flag.BoolVar(&c.probe, "probe-keys", false, "print raw key codes from the keyboard and exit (Ctrl-C to stop)")
	flag.BoolVar(&c.ver, "version", false, "print version and exit")
	flag.Parse()
	return c
}

func main() {
	cfg := parseFlags()
	switch {
	case cfg.ver:
		fmt.Println("droid-beacon", version)
	case cfg.probe:
		if err := probeKeys(cfg); err != nil {
			fatal(err)
		}
	default:
		if err := run(cfg); err != nil {
			fatal(err)
		}
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "droid-beacon:", err)
	os.Exit(1)
}

// closeOrWarn closes c at exit and reports a failure on stderr, the only
// place left to report it once the UI is gone.
func closeOrWarn(what string, c interface{ Close() error }) {
	if err := c.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "droid-beacon: closing %s: %v\n", what, err)
	}
}

func probeKeys(cfg config) error {
	path := cfg.kbd
	if path == "" {
		var err error
		if path, err = input.FindKeyboard(); err != nil {
			return err
		}
	}
	r, err := input.OpenEvdev(path)
	if err != nil {
		return err
	}
	defer closeOrWarn("keyboard", r)
	fmt.Printf("reading %s - press keys (Ctrl-C to quit)\n", path)
	for {
		code, val, err := r.Next()
		if err != nil {
			return err
		}
		fmt.Printf("code=%-4d value=%d\n", code, val)
	}
}

// openRadio picks the radio backend. With "auto" that is the helper service the
// .deb installs, which works as an ordinary user and in the Gh0st OS sandbox.
// The helper only sends beacons from the table on hci0, so the scanner and the
// controller flags use the controller directly, which needs capabilities.
func openRadio(cfg config) (radio.Radio, error) {
	backend := cfg.radio
	if backend == "auto" {
		backend = "hci"
		if _, err := os.Stat(helper.SocketPath); err == nil && !cfg.scanner && cfg.hci == 0 && cfg.channel == "auto" {
			backend = "helper"
		}
	}
	switch backend {
	case "sim":
		return &radio.Sim{Log: func(s string) { fmt.Fprintln(os.Stderr, s) }}, nil
	case "helper":
		return &helper.Client{Path: helper.SocketPath}, nil
	case "hci":
	default:
		return nil, fmt.Errorf("unknown -radio %q", cfg.radio)
	}

	var r *radio.HCI
	var err error
	switch cfg.channel {
	case "user", "raw":
		r, err = radio.NewHCI(cfg.hci, cfg.channel == "user")
	case "auto":
		if r, err = radio.NewHCI(cfg.hci, true); err != nil {
			fmt.Fprintln(os.Stderr, "droid-beacon: exclusive HCI channel unavailable, using the shared raw channel:", err)
			r, err = radio.NewHCI(cfg.hci, false)
		}
	default:
		return nil, fmt.Errorf("unknown -hci-channel %q", cfg.channel)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "droid-beacon: radio unavailable:", err)
		return radio.Unavailable{Err: err}, nil
	}
	return r, nil
}

func run(cfg config) error {
	// Radio. If the controller cannot be opened the UI still starts and shows
	// the error when you try to broadcast or scan.
	rd, err := openRadio(cfg)
	if err != nil {
		return err
	}
	defer closeOrWarn("radio", rd) // also switches advertising off

	// Display.
	var disp display.Display
	switch cfg.display {
	case "fb":
		d, err := display.OpenFB(cfg.fb, cfg.rotate)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "droid-beacon: display", d)
		disp = d
	case "png":
		d, err := display.NewPNG(cfg.pngDir, cfg.pngScl)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "droid-beacon: writing", filepath.Join(cfg.pngDir, "latest.png"))
		disp = d
	default:
		return fmt.Errorf("unknown -display %q", cfg.display)
	}
	defer closeOrWarn("display", disp)

	// Keys.
	keys := make(chan input.Key, 32)
	km := input.DefaultKeymap()
	if err := input.ParseKeymap(cfg.keymap, km); err != nil {
		return err
	}
	link := ghost.Open() // nil on stock firmware
	var kbd *input.Evdev // nil with -input stdin, and while paused
	openKbd := func() error { return nil }
	if cfg.input == "evdev" || (cfg.input == "auto" && cfg.display == "fb") {
		openKbd = func() error {
			path := cfg.kbd
			if path == "" {
				var err error
				if path, err = input.FindKeyboard(); err != nil {
					return err
				}
			}
			r, err := input.OpenEvdev(path)
			if err != nil {
				return err
			}
			kbd = r
			// A fresh channel each time: a key from before a pause must not act
			// after it.
			keys = make(chan input.Key, 32)
			go input.PumpEvdev(r, km, link != nil, keys)
			return nil
		}
	} else {
		s := input.OpenStdin()
		defer s.Close()
		go input.PumpStdin(keys)
	}
	closeKbd := func() {
		if kbd != nil {
			closeOrWarn("keyboard", kbd)
			kbd, keys = nil, nil
		}
	}
	if err := openKbd(); err != nil {
		return err
	}
	defer closeKbd()

	a := app.NewApp(rd, cfg.logDir, time.Now)
	a.ScannerEnabled = cfg.scanner
	a.Version = version
	a.RootBack = link.CloseHint
	if cfg.noSplsh {
		a.SkipSplash()
	}
	defer func() {
		if err := a.Shutdown(); err != nil {
			fmt.Fprintln(os.Stderr, "droid-beacon: shutdown:", err)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)

	canvas := gfx.NewCanvas(gfx.ScreenW, gfx.ScreenH)
	// The timer runs only while something on the screen moves; its rate depends
	// on what does (see App.FrameInterval). A key press redraws at once, so input
	// feels immediate at the slow rate and wakes a still screen.
	timer := time.NewTimer(0) // draws the first frame
	defer timer.Stop()
	frame := func() error {
		a.Tick()
		a.Render(canvas)
		link.Awake(a.OnAir()) // a dark screen would pause the app and end the broadcast
		if err := disp.Present(canvas); err != nil {
			return err
		}
		timer.Stop()
		if d := a.FrameInterval(); d > 0 {
			timer.Reset(d)
		}
		return nil
	}
	paused := false
	for !a.Quit {
		select {
		case k := <-keys:
			if paused {
				continue // pressed just before the pause
			}
			a.HandleKey(k)
			if a.Quit {
				break
			}
			if err := frame(); err != nil {
				return err
			}
		case <-timer.C:
			if err := frame(); err != nil {
				return err
			}
		case ev := <-link.Events():
			switch {
			case ev == "pause" && !paused:
				paused = true
				timer.Stop()
				a.Pause()
				link.Awake(false)
				closeKbd()
				disp.Hide()
			case ev == "resume" && paused:
				paused = false
				if err := openKbd(); err != nil {
					return err
				}
				a.Resume()
				if err := frame(); err != nil {
					return err
				}
			}
			if ev == "pause" {
				link.Paused()
			}
		case <-sig:
			a.Quit = true
		}
	}
	return nil
}
