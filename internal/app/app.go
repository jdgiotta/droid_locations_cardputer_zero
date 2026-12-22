package app

import (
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

// FrameInterval is how long the main loop should wait before the next redraw.
func (a *App) FrameInterval() time.Duration {
	if a.screen == ScreenJump || a.broadcasting || a.testing || a.exitHolding {
		return FastFrame
	}
	return SlowFrame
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
	a.enteredAt = a.started
	return a
}

func (a *App) setStatus(s string) {
	a.status, a.statusAt = s, a.now()
}

func (a *App) goTo(s Screen) {
	a.screen = s
	a.enteredAt = a.now()
}

// SkipSplash jumps straight to the beacon list, skipping the title screen
// and the jump.
func (a *App) SkipSplash() { a.goTo(ScreenMenu) }

// Shutdown stops anything still on the air. Controllers keep advertising after
// the process exits unless it is switched off, so this must always run.
func (a *App) Shutdown() {
	a.stopBroadcast()
	a.stopScan()
}

// ---------------------------------------------------------------- broadcast

// advertise starts advertising adv. If the start fails part-way the controller
// may still have been enabled, so make sure nothing is left on the air.
func (a *App) advertise(adv []byte) error {
	if err := a.radio.StartAdvertising(adv); err != nil {
		_ = a.radio.StopAdvertising()
		return err
	}
	return nil
}

func (a *App) startBroadcast(adv []byte) error {
	a.stopScan()
	return a.advertise(adv)
}

func (a *App) stopBroadcast() {
	if a.broadcasting || a.testing {
		_ = a.radio.StopAdvertising()
	}
	a.broadcasting = false
	a.testing = false
}

func (a *App) toggleBroadcast() {
	if a.broadcasting {
		a.stopBroadcast()
		return
	}
	if err := a.startBroadcast(beacon.Beacons[a.current].Adv); err != nil {
		a.setStatus("BLE: " + err.Error())
		return
	}
	a.broadcasting = true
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
	a.stopBroadcast()
	if a.scanning {
		return nil
	}
	if err := a.radio.StartScan(a.active, a.onReport); err != nil {
		return err
	}
	a.scanning = true
	return nil
}

func (a *App) stopScan() {
	if a.scanning {
		_ = a.radio.StopScan()
	}
	a.scanning = false
	a.csv.Flush()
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
	for n := 0; n < 256; n++ {
		select {
		case r := <-a.reports:
			if !a.scanning {
				continue
			}
			a.csv.Write(r)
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
		}

	case ScreenBroadcast:
		switch k {
		case input.KeyEnter:
			a.toggleBroadcast()
		case input.KeyBack:
			a.stopBroadcast()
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
			a.active = !a.active
			a.stopScan()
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
			a.stopScan()
			a.csv.Close()
			a.csv = nil
			a.goTo(ScreenMenu)
		}

	case ScreenDetail:
		switch k {
		case input.KeyTest:
			if a.testing {
				a.stopBroadcast()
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
			a.stopScan()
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
				a.stopBroadcast()
				if err := a.startScan(); err != nil {
					a.setStatus("BLE: " + err.Error())
				}
			}
			a.goTo(ScreenScan)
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
	a.drainReports()
	a.clampSel()
	if a.csv != nil && now.Sub(a.lastFlush) > 2*time.Second {
		a.csv.Flush()
		a.lastFlush = now
	}
	if a.status != "" && now.Sub(a.statusAt) > statusLife {
		a.status = ""
	}
}
