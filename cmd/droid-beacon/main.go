// Droid Beacon for the M5Stack Cardputer Zero (Raspberry Pi CM0, Linux).
//
// Broadcasts the BLE location beacons used at Star Wars: Galaxy's Edge
// (manufacturer ID 0x0183) and scans/records advertisements to discover new
// ones. Pure Go standard library: raw HCI sockets for BLE, the Linux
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
	"droidbeacon/internal/input"
	"droidbeacon/internal/radio"
)

var version = "0.2.9"

type config struct {
	radio   string
	hci     int
	channel string
	display string
	fb      string
	rotate  int
	input   string
	kbd     string
	grab    bool
	keymap  string
	logDir  string
	pngDir  string
	pngScl  int
	webAddr string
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
	flag.StringVar(&c.radio, "radio", "hci", "radio backend: hci | sim (fake radio for UI development)")
	flag.IntVar(&c.hci, "hci", 0, "Bluetooth controller number (hciN)")
	flag.StringVar(&c.channel, "hci-channel", "auto", "HCI channel: auto (user, else raw) | user (exclusive; takes the controller from bluetoothd while running) | raw (shared; command results can be confused with other senders')")
	flag.StringVar(&c.display, "display", "fb", "display backend: fb | png | web (desktop emulator in a browser)")
	flag.StringVar(&c.fb, "fb", "", "framebuffer device (default: auto /dev/fb_lcd, /dev/fb1, /dev/fb0)")
	flag.IntVar(&c.rotate, "rotate", -1, "rotate UI onto the framebuffer: 0|90|180|270 (default: auto)")
	flag.StringVar(&c.input, "input", "auto", "key source: auto (evdev with fb, the page with web, else stdin) | evdev | stdin | web")
	flag.StringVar(&c.kbd, "kbd", "", "keyboard evdev device (default: auto-detect TCA8418)")
	flag.BoolVar(&c.grab, "grab", false, "EVIOCGRAB the keyboard so other programs do not see the keys")
	flag.StringVar(&c.keymap, "keymap", "", "key overrides, e.g. up=103,down=108,back=14 (see -probe-keys)")
	flag.StringVar(&c.logDir, "logdir", filepath.Join(base, "DroidBeacon", "logs"), "directory for ble_scan_NNN.csv logs")
	flag.StringVar(&c.pngDir, "png-dir", "/tmp/droid-beacon", "output directory for -display png")
	flag.IntVar(&c.pngScl, "png-scale", 2, "PNG enlargement factor")
	flag.StringVar(&c.webAddr, "web-addr", "127.0.0.1:8320", "listen address for -display web")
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
	r, err := input.OpenEvdev(path, false)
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

func run(cfg config) error {
	// Radio. If the controller cannot be opened the UI still starts and shows
	// the error when you try to broadcast or scan.
	var rd radio.Radio
	switch cfg.radio {
	case "sim":
		rd = &radio.Sim{Log: func(s string) { fmt.Fprintln(os.Stderr, s) }}
	case "hci":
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
			return fmt.Errorf("unknown -hci-channel %q", cfg.channel)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "droid-beacon: radio unavailable:", err)
			rd = radio.Unavailable{Err: err}
		} else {
			rd = r
		}
	default:
		return fmt.Errorf("unknown -radio %q", cfg.radio)
	}
	defer closeOrWarn("radio", rd) // also switches advertising off

	// Display.
	var disp display.Display
	var web input.EventSource
	switch cfg.display {
	case "fb":
		path := cfg.fb
		if path == "" {
			path = os.Getenv("APPLAUNCH_LINUX_FBDEV_DEVICE")
		}
		d, err := display.OpenFB(path, cfg.rotate)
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
	case "web":
		d, keys, err := openEmulator(cfg.webAddr)
		if err != nil {
			return err
		}
		disp, web = d, keys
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
	src := cfg.input
	if src == "auto" {
		switch cfg.display {
		case "fb":
			src = "evdev"
		case "web":
			src = "web"
		default:
			src = "stdin"
		}
	}
	switch src {
	case "web":
		if web == nil {
			return fmt.Errorf("-input web needs -display web")
		}
		go input.PumpEvents(web, km, keys)
	case "evdev":
		path := cfg.kbd
		if path == "" {
			var err error
			if path, err = input.FindKeyboard(); err != nil {
				return err
			}
		}
		r, err := input.OpenEvdev(path, cfg.grab)
		if err != nil {
			return err
		}
		defer closeOrWarn("keyboard", r)
		go input.PumpEvents(r, km, keys)
	case "stdin":
		s := input.OpenStdin()
		defer s.Close()
		go input.PumpStdin(keys)
	default:
		return fmt.Errorf("unknown -input %q", cfg.input)
	}

	a := app.NewApp(rd, cfg.logDir, time.Now)
	a.ScannerEnabled = cfg.scanner
	a.Version = version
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
	frame := func() error {
		a.Tick()
		a.Render(canvas)
		return disp.Present(canvas)
	}
	// The frame rate adapts to what is on screen (see App.FrameInterval).
	// A key press redraws at once, so input feels immediate at the slow rate.
	timer := time.NewTimer(a.FrameInterval())
	defer timer.Stop()
	for !a.Quit {
		select {
		case k := <-keys:
			a.HandleKey(k)
			if a.Quit {
				break
			}
			if err := frame(); err != nil {
				return err
			}
			if !timer.Stop() {
				<-timer.C
			}
			timer.Reset(a.FrameInterval())
		case <-timer.C:
			if err := frame(); err != nil {
				return err
			}
			timer.Reset(a.FrameInterval())
		case <-sig:
			a.Quit = true
		}
	}
	return nil
}
