package app

import (
	"errors"
	"time"

	"droidbeacon/internal/beacon"
	"droidbeacon/internal/input"
	"droidbeacon/internal/radio"
)

// Screen is one page of the UI.
type Screen int

const (
	ScreenSplash Screen = iota // title screen, waits for a key
	ScreenJump                 // white starfield jump, then the menu
	ScreenMenu
	ScreenBroadcast
	ScreenScan
	ScreenDetail
)

const (
	jumpDuration = 1600 * time.Millisecond
	statusLife   = 4 * time.Second
)

// Redraw intervals. Fast motion (the lightspeed jump, broadcast waves, the
// hold-to-exit bar) needs ~30 fps; everything else animates slowly and runs at
// 10 fps to save CPU and SPI traffic. The jump sizes its motion trails from
// FastFrame.
const (
	FastFrame = 33 * time.Millisecond
	SlowFrame = 100 * time.Millisecond
)

// settleAfter is how long the decoration (stars, pulses) keeps moving after the
// last key press. Then it stands still, so an idle app uses no CPU or battery.
const settleAfter = 10 * time.Second

// keepAliveEvery is how often a radio that needs it hears that the app is alive.
const keepAliveEvery = time.Second

// FrameInterval is how long the main loop should wait before the next redraw.
// 0 means nothing on the screen changes until the next key press.
func (a *App) FrameInterval() time.Duration {
	switch {
	case a.screen == ScreenJump || a.exitHolding:
		return FastFrame
	case a.OnAir():
		if a.settled {
			return SlowFrame
		}
		return FastFrame
	case a.scanning || a.status != "" || !a.settled:
		return SlowFrame
	}
	return 0
}

// OnAir reports whether a beacon is being broadcast.
func (a *App) OnAir() bool { return a.broadcasting || a.testing }

func (a *App) wake() { a.activeAt, a.settled = a.now(), false }

// Pause is called when the OS puts another app in front. The broadcast ends:
// the app is about to be frozen and could not stop it any more.
func (a *App) Pause() {
	a.exitHolding = false
	if a.OnAir() {
		// Gh0st OS wants an answer within 100 ms, so do not wait if the radio
		// can finish the job without us.
		if r, ok := a.radio.(interface{ Abandon() }); ok {
			r.Abandon()
			a.broadcasting, a.testing, a.paused = false, false, true
		} else if a.stopBroadcast() == nil {
			a.paused = true
		}
	}
	if a.scanning && a.stopScan() == nil {
		a.rescan = true
	}
}

// Resume is called when the app is back in front.
func (a *App) Resume() {
	a.wake()
	if a.paused {
		a.setStatus("Broadcast stopped while you were away")
	}
	if a.rescan || a.paused && a.screen == ScreenDetail {
		if err := a.startScan(); err != nil {
			a.setStatus("BLE: " + err.Error())
		}
	}
	a.paused, a.rescan = false, false
}

// App is the whole UI state machine. It is single-threaded: key presses,
// ticks and rendering all happen on the main goroutine. The radio's reader
// goroutine only pushes reports into a channel.
type App struct {
	radio  radio.Radio
	logDir string
	now    func() time.Time

	screen    Screen
	enteredAt time.Time
	started   time.Time
	Quit      bool

	activeAt time.Time // last key press or screen change
	settled  bool      // the decoration stands still (see settleAfter)

	// RootBack, when set, is called for Back on the beacon list, where there is
	// nothing to go back to.
	RootBack func()

	paused, rescan bool // what Pause stopped
	aliveAt        time.Time

	// ScannerEnabled turns on the BLE scanner (the s key and its screens). It is
	// off by default until the scanner has been tested on real beacons; while
	// off, no scan commands are sent and no log files are created.
	ScannerEnabled bool

	// Version is shown in a corner of the splash screen when set.
	Version string

	// beacon list / broadcast
	cursor       int
	current      int
	broadcasting bool
	counts       []int // per-beacon starts, this session

	// scanner
	reports   chan radio.AdvReport
	scanning  bool
	active    bool
	filter    Filter
	log       *ScanLog
	selPos    int
	selSeen   *Seen // entry under the cursor (kept stable as new captures arrive); nil = follow the top
	detail    *Seen
	testing   bool // test-broadcasting the captured payload from the detail screen
	scanStart time.Time
	csv       *csvLog
	csvPath   string
	lastFlush time.Time

	status   string
	statusAt time.Time

	// Esc is being held long enough to show the exit warning bar.
	exitHolding bool
	exitHoldAt  time.Time
}

func NewApp(r radio.Radio, logDir string, now func() time.Time) *App {
	a := &App{
		radio: r, logDir: logDir, now: now,
		counts:  make([]int, len(beacon.Beacons)),
		reports: make(chan radio.AdvReport, 512),
		log:     NewScanLog(),
	}
	a.started = now()
	a.enteredAt, a.activeAt = a.started, a.started
	return a
}

func (a *App) setStatus(s string) {
	a.status, a.statusAt = s, a.now()
}

func (a *App) goTo(s Screen) {
	a.screen = s
	a.enteredAt = a.now()
	a.wake()
}

// SkipSplash jumps straight to the beacon list, skipping the title screen
// and the jump.
func (a *App) SkipSplash() { a.goTo(ScreenMenu) }

// Shutdown stops anything still on the air and closes the scan log.
// Controllers keep advertising after the process exits unless it is switched
// off, so this must always run. The UI is gone by then, so errors are returned
// for the caller to report.
func (a *App) Shutdown() error {
	err := errors.Join(a.stopBroadcast(), a.stopScan(), a.csv.Close())
	a.csv = nil
	return err
}

// ---------------------------------------------------------------- broadcast

// advertise starts advertising adv. If the start fails part-way the controller
// may still have been enabled, so make sure nothing is left on the air.
func (a *App) advertise(adv []byte) error {
	if err := a.radio.StartAdvertising(adv); err != nil {
		_ = a.radio.StopAdvertising() // best-effort cleanup; the start error is what matters
		return err
	}
	return nil
}

func (a *App) startBroadcast(adv []byte) error {
	if err := a.stopScan(); err != nil {
		return err
	}
	return a.advertise(adv)
}

// stopBroadcast switches advertising off. If the controller refuses, the
// beacon may still be on the air, so the state stays "broadcasting", the error
// is shown, and the caller should not move on (the user can try again).
func (a *App) stopBroadcast() error {
	if a.broadcasting || a.testing {
		if err := a.radio.StopAdvertising(); err != nil {
			a.setStatus("BLE: could not stop broadcast: " + err.Error())
			return err
		}
	}
	a.broadcasting = false
	a.testing = false
	return nil
}

func (a *App) toggleBroadcast() {
	if a.broadcasting {
		_ = a.stopBroadcast() // on failure the status line already says so
		return
	}
	if err := a.startBroadcast(beacon.Beacons[a.current].Adv); err != nil {
		a.setStatus("BLE: " + err.Error())
		return
	}
	a.broadcasting, a.aliveAt = true, a.now()
	a.counts[a.current]++
}

func (a *App) openBeacon(i int) {
	if i < 0 || i >= len(beacon.Beacons) {
		return
	}
	a.cursor, a.current = i, i
	a.goTo(ScreenBroadcast)
}

// ------------------------------------------------------------------ scanner

func (a *App) startScan() error {
	if err := a.stopBroadcast(); err != nil {
		return err
	}
	if a.scanning {
		return nil
	}
	if err := a.radio.StartScan(a.active, a.onReport); err != nil {
		return err
	}
	a.scanning = true
	return nil
}

// stopScan switches scanning off and flushes the log. Like stopBroadcast, a
// refused stop keeps the state and shows the error.
func (a *App) stopScan() error {
	if a.scanning {
		if err := a.radio.StopScan(); err != nil {
			a.setStatus("BLE: could not stop scan: " + err.Error())
			return err
		}
	}
	a.scanning = false
	a.logErr(a.csv.Flush())
	return nil
}

// logErr handles a scan-log write error: it is shown once and logging stops
// for this session (the list on screen keeps working), so a full or removed
// SD card does not silently drop captures.
func (a *App) logErr(err error) {
	if err == nil || a.csv == nil {
		return
	}
	a.setStatus("log: " + err.Error() + " (logging stopped)")
	_ = a.csv.Close() // already failing; the first error is the one shown
	a.csv = nil
}

// onReport runs on the radio goroutine.
func (a *App) onReport(r radio.AdvReport) {
	select {
	case a.reports <- r:
	default: // UI is behind; drop rather than block the HCI reader
	}
}

func (a *App) openScan() {
	if err := a.startScan(); err != nil {
		a.setStatus("BLE: " + err.Error())
		return
	}
	if a.csv == nil {
		a.scanStart = a.now()
		a.log.Clear() // a new session starts with an empty list, matching its new CSV
		if c, err := openCSVLog(a.logDir, a.scanStart); err != nil {
			a.setStatus("log: " + err.Error())
		} else {
			a.csv, a.csvPath = c, c.path
		}
	}
	a.selPos, a.selSeen = 0, nil
	a.goTo(ScreenScan)
}

func (a *App) drainReports() {
	for range 256 {
		select {
		case r := <-a.reports:
			if !a.scanning {
				continue
			}
			a.logErr(a.csv.Write(r))
			a.log.Add(r)
		default:
			return
		}
	}
}

// -------------------------------------------------------------------- input

// testPayload builds the advertising payload for re-broadcasting a captured
// Disney beacon: Flags + Manufacturer Specific Data. Only company 0x0183 with
// 2-24 bytes of data is allowed (7 header bytes + data must fit in 31), so arbitrary captures cannot be replayed.
func testPayload(s *Seen) ([]byte, bool) {
	if s == nil || !s.HasCompany || s.Company != beacon.DisneyCompanyID || len(s.Mfg) < 2 || len(s.Mfg) > 24 {
		return nil, false
	}
	p := []byte{0x02, 0x01, 0x06, byte(len(s.Mfg) + 3), 0xFF, 0x83, 0x01}
	return append(p, s.Mfg...), true
}

func (a *App) visible() []*Seen { return a.log.View(a.filter) }

func (a *App) clampSel() {
	v := a.visible()
	if a.selSeen != nil {
		for i, s := range v {
			if s == a.selSeen {
				a.selPos = i
				return
			}
		}
	}
	if a.selPos >= len(v) {
		a.selPos = len(v) - 1
	}
	if a.selPos < 0 {
		a.selPos = 0
	}
	// Track the selected entry once the cursor leaves the top, so new captures
	// (which are inserted at the top) do not move the highlight to another item.
	a.selSeen = nil
	if a.selPos > 0 && a.selPos < len(v) {
		a.selSeen = v[a.selPos]
	}
}

// HandleKey applies one key press.
func (a *App) HandleKey(k input.Key) {
	a.wake()
	// Hold-Esc-to-exit works the same on every screen.
	switch k {
	case input.KeyExitWarn:
		a.exitHolding, a.exitHoldAt = true, a.now()
		return
	case input.KeyExitCancel:
		a.exitHolding = false
		return
	case input.KeyQuit:
		a.Quit = true
		return
	default: // every other key is handled per screen below
	}

	switch a.screen {
	case ScreenSplash:
		a.goTo(ScreenJump) // any key starts the jump

	case ScreenJump:
		a.goTo(ScreenMenu) // any key skips it

	case ScreenMenu:
		switch {
		case k == input.KeyUp && a.cursor > 0:
			a.cursor--
		case k == input.KeyDown && a.cursor+1 < len(beacon.Beacons):
			a.cursor++
		case k.Digit() >= 0:
			a.openBeacon(k.Digit())
		case k == input.KeyEnter:
			a.openBeacon(a.cursor)
		case k == input.KeyScan && a.ScannerEnabled:
			a.openScan()
		case k == input.KeyBack && a.RootBack != nil:
			a.RootBack()
		}

	case ScreenBroadcast:
		switch k {
		case input.KeyEnter:
			a.toggleBroadcast()
		case input.KeyBack:
			if a.stopBroadcast() != nil {
				return // still on the air: stay here so the user can retry
			}
			a.goTo(ScreenMenu)
		case input.KeyLeft, input.KeyUp:
			if a.current > 0 && !a.broadcasting {
				a.current--
				a.cursor = a.current
			}
		case input.KeyRight, input.KeyDown:
			if a.current+1 < len(beacon.Beacons) && !a.broadcasting {
				a.current++
				a.cursor = a.current
			}
		default: // other keys do nothing on this screen
		}

	case ScreenScan:
		switch k {
		case input.KeyUp:
			if a.selPos > 0 {
				a.selPos--
				a.selSeen = nil
			}
		case input.KeyDown:
			if a.selPos+1 < len(a.visible()) {
				a.selPos++
				a.selSeen = nil
			}
		case input.KeyFilter:
			a.filter = (a.filter + 1) % filterCount
			a.selPos, a.selSeen = 0, nil
		case input.KeyActive:
			if a.stopScan() != nil {
				return
			}
			a.active = !a.active
			if err := a.startScan(); err != nil {
				a.setStatus("BLE: " + err.Error())
			}
		case input.KeyClear:
			a.log.Clear()
			a.selPos, a.selSeen = 0, nil
		case input.KeyEnter:
			if v := a.visible(); a.selPos < len(v) {
				a.detail = v[a.selPos]
				a.goTo(ScreenDetail)
			}
		case input.KeyBack:
			if a.stopScan() != nil {
				return
			}
			if err := a.csv.Close(); err != nil {
				a.setStatus("log: " + err.Error())
			}
			a.csv = nil
			a.goTo(ScreenMenu)
		default: // other keys do nothing on this screen
		}

	case ScreenDetail:
		switch k {
		case input.KeyTest:
			if a.testing {
				if a.stopBroadcast() != nil {
					return
				}
				if err := a.startScan(); err != nil {
					a.setStatus("BLE: " + err.Error())
				}
				return
			}
			p, ok := testPayload(a.detail)
			if !ok {
				a.setStatus("test-broadcast: Disney 0x0183 only")
				return
			}
			if a.stopScan() != nil {
				return
			}
			if err := a.advertise(p); err != nil {
				msg := "BLE: " + err.Error()
				if serr := a.startScan(); serr != nil {
					msg += "; scan: " + serr.Error()
				}
				a.setStatus(msg)
				return
			}
			a.testing = true
		case input.KeyBack:
			if a.testing {
				if a.stopBroadcast() != nil {
					return
				}
				if err := a.startScan(); err != nil {
					a.setStatus("BLE: " + err.Error())
				}
			}
			a.goTo(ScreenScan)
		default: // other keys do nothing on this screen
		}
	}
	a.clampSel()
}

// Tick advances time-based state. Call it every frame.
func (a *App) Tick() {
	now := a.now()
	if a.screen == ScreenJump && now.Sub(a.enteredAt) > jumpDuration {
		a.goTo(ScreenMenu)
	}
	a.settled = now.Sub(a.activeAt) >= settleAfter
	a.keepAlive(now)
	a.drainReports()
	a.clampSel()
	if a.csv != nil && now.Sub(a.lastFlush) > 2*time.Second {
		a.logErr(a.csv.Flush())
		a.lastFlush = now
	}
	if a.status != "" && now.Sub(a.statusAt) > statusLife {
		a.status = ""
	}
}

// keepAlive tells a radio that runs in another process that the app is still
// there, and notices when that process ended the broadcast.
func (a *App) keepAlive(now time.Time) {
	r, ok := a.radio.(interface{ KeepAlive() error })
	if !ok || !a.broadcasting || now.Sub(a.aliveAt) < keepAliveEvery {
		return
	}
	a.aliveAt = now
	if err := r.KeepAlive(); err != nil {
		a.broadcasting = false
		a.setStatus("BLE: " + err.Error())
	}
}
