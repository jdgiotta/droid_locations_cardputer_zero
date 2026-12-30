package app

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"droidbeacon/internal/beacon"
	"droidbeacon/internal/display"
	"droidbeacon/internal/gfx"
	"droidbeacon/internal/hci"
	"droidbeacon/internal/input"
	"droidbeacon/internal/radio"
)

// fakeRadio records calls.
type fakeRadio struct {
	adv      [][]byte
	advOn    bool
	scanOn   bool
	scanCB   func(radio.AdvReport)
	failAdv  error
	failStop error // returned by StopAdvertising and StopScan while set
}

func (f *fakeRadio) Name() string { return "fake" }

func (f *fakeRadio) StartAdvertising(p []byte) error {
	if f.failAdv != nil {
		return f.failAdv
	}
	f.adv = append(f.adv, append([]byte(nil), p...))
	f.advOn = true
	return nil
}

func (f *fakeRadio) StopAdvertising() error {
	if f.failStop != nil {
		return f.failStop
	}
	f.advOn = false
	return nil
}

func (f *fakeRadio) StartScan(_ bool, cb func(radio.AdvReport)) error {
	f.scanOn, f.scanCB = true, cb
	return nil
}

func (f *fakeRadio) StopScan() error {
	if f.failStop != nil {
		return f.failStop
	}
	f.scanOn = false
	return nil
}

func (f *fakeRadio) Close() error { return nil }

func newTestApp(t *testing.T) (*App, *fakeRadio, *time.Time) {
	t.Helper()
	fr := &fakeRadio{}
	clock := time.Unix(1_700_000_000, 0)
	a := NewApp(fr, t.TempDir(), func() time.Time { return clock })
	a.ScannerEnabled = true // the scanner tests exercise it; it is off by default in the app
	return a, fr, &clock
}

// mustGlob is filepath.Glob for tests: a bad pattern fails the test.
func mustGlob(t *testing.T, pattern string) []string {
	t.Helper()
	m, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func skipIntro(a *App) {
	a.HandleKey(input.KeyEnter) // title -> jump
	a.HandleKey(input.KeyEnter) // jump -> menu
}

func TestIntroSequence(t *testing.T) {
	a, _, clock := newTestApp(t)
	if a.screen != ScreenSplash {
		t.Fatal("should start on the title screen")
	}
	*clock = clock.Add(10 * time.Minute) // the title screen must wait for a key
	a.Tick()
	if a.screen != ScreenSplash {
		t.Fatal("title screen advanced without a key press")
	}
	a.HandleKey(input.KeyDown) // any key
	if a.screen != ScreenJump {
		t.Fatalf("screen = %v, want jump", a.screen)
	}
	*clock = clock.Add(jumpDuration / 2)
	a.Tick()
	if a.screen != ScreenJump {
		t.Fatal("jump ended early")
	}
	*clock = clock.Add(jumpDuration)
	a.Tick()
	if a.screen != ScreenMenu {
		t.Fatalf("screen = %v after the jump, want menu", a.screen)
	}

	b, _, _ := newTestApp(t) // a key during the jump skips it
	b.HandleKey(input.KeyEnter)
	b.HandleKey(input.KeyEnter)
	if b.screen != ScreenMenu {
		t.Error("key during the jump should go to the menu")
	}
	c, _, _ := newTestApp(t)
	c.SkipSplash()
	if c.screen != ScreenMenu {
		t.Error("SkipSplash should go to the menu")
	}
}

func TestBroadcastFlowAndCounter(t *testing.T) {
	a, fr, _ := newTestApp(t)
	skipIntro(a)
	if a.screen != ScreenMenu {
		t.Fatal("splash should skip to menu")
	}
	a.HandleKey(input.KeyDigit1 + 2) // beacon 3
	if a.screen != ScreenBroadcast || a.current != 2 {
		t.Fatalf("screen=%v current=%d", a.screen, a.current)
	}
	a.HandleKey(input.KeyEnter)
	if !a.broadcasting || !fr.advOn || a.counts[2] != 1 {
		t.Fatalf("start failed: b=%v on=%v counts=%v", a.broadcasting, fr.advOn, a.counts)
	}
	if !bytes.Equal(fr.adv[0], beacon.Beacons[2].Adv) {
		t.Errorf("sent % X", fr.adv[0])
	}
	a.HandleKey(input.KeyEnter) // stop
	a.HandleKey(input.KeyEnter) // start again
	if a.counts[2] != 2 {
		t.Errorf("counter = %d, want 2 (per start)", a.counts[2])
	}
	if a.counts[0] != 0 {
		t.Error("counter leaked to another beacon")
	}
	a.HandleKey(input.KeyBack)
	if fr.advOn || a.broadcasting || a.screen != ScreenMenu {
		t.Error("Back must stop the broadcast")
	}
	a.HandleKey(input.KeyBack)
	if a.Quit {
		t.Error("a short Back at the menu must not quit (only a long press does)")
	}
	a.HandleKey(input.KeyQuit)
	if !a.Quit {
		t.Error("Quit (long-press Esc) at menu should quit")
	}
}

func TestBroadcastErrorShown(t *testing.T) {
	a, fr, _ := newTestApp(t)
	fr.failAdv = &hci.Error{Op: 0x2006, Status: 0x0C}
	skipIntro(a)
	a.HandleKey(input.KeyDigit1)
	a.HandleKey(input.KeyEnter)
	if a.broadcasting || a.counts[0] != 0 || !strings.Contains(a.status, "command disallowed") {
		t.Errorf("b=%v counts=%v status=%q", a.broadcasting, a.counts, a.status)
	}
}

func disneyReport(mfg []byte, rssi int8, at time.Time) radio.AdvReport {
	d := append([]byte{0x02, 0x01, 0x06, byte(len(mfg) + 3), 0xFF, 0x83, 0x01}, mfg...)
	return radio.AdvReport{Time: at, AddrType: 1, RSSI: rssi, Data: d}
}

func TestScanFlow(t *testing.T) {
	a, fr, clock := newTestApp(t)
	skipIntro(a)
	a.HandleKey(input.KeyScan)
	if a.screen != ScreenScan || !fr.scanOn {
		t.Fatal("scan did not start")
	}
	newB := []byte{0x0A, 0x04, 0x0C, 0x02, 0xA6, 0x01}
	known := []byte{0x0A, 0x04, 0x01, 0x02, 0xA6, 0x01}
	apple := radio.AdvReport{Time: *clock, RSSI: -60, Data: []byte{0x02, 0x01, 0x06, 0x05, 0xFF, 0x4C, 0x00, 1, 2}}
	for i := range 3 {
		fr.scanCB(disneyReport(newB, int8(-70+i*5), *clock))
	}
	fr.scanCB(disneyReport(known, -50, *clock))
	fr.scanCB(apple)
	a.Tick()

	if len(a.log.items) != 3 || a.log.Total != 5 {
		t.Fatalf("items=%d total=%d", len(a.log.items), a.log.Total)
	}
	s := a.log.byKey[string(disneyReport(newB, 0, *clock).Data)]
	if s.Tag != beacon.TagNew || s.Count != 3 || s.RSSIMax != -60 || s.RSSI != -60 {
		t.Errorf("new beacon entry = %+v", s)
	}
	a.HandleKey(input.KeyFilter) // hide noise
	if n := len(a.visible()); n != 2 {
		t.Errorf("hide noise shows %d", n)
	}
	a.HandleKey(input.KeyFilter) // Disney only
	if n := len(a.visible()); n != 2 {
		t.Errorf("Disney only shows %d", n)
	}

	// detail + test broadcast of a captured Disney payload
	a.HandleKey(input.KeyEnter)
	if a.screen != ScreenDetail {
		t.Fatal("detail not opened")
	}
	a.HandleKey(input.KeyTest)
	if !a.testing || !fr.advOn || fr.scanOn {
		t.Fatalf("test broadcast: testing=%v adv=%v scan=%v", a.testing, fr.advOn, fr.scanOn)
	}
	got := fr.adv[len(fr.adv)-1]
	if len(got) != 13 || !bytes.Equal(got[:7], []byte{2, 1, 6, 9, 0xFF, 0x83, 1}) {
		t.Errorf("test payload % X", got)
	}
	a.HandleKey(input.KeyBack)
	if fr.advOn || !fr.scanOn || a.screen != ScreenScan {
		t.Error("leaving detail must stop test broadcast and resume scanning")
	}

	// clear + leave
	a.HandleKey(input.KeyClear)
	if len(a.log.items) != 0 {
		t.Error("clear failed")
	}
	a.HandleKey(input.KeyBack)
	if fr.scanOn || a.screen != ScreenMenu {
		t.Error("Back must stop scanning")
	}

	// CSV log written
	files := mustGlob(t, filepath.Join(a.logDir, "ble_scan_*.csv"))
	if len(files) != 1 {
		t.Fatalf("csv files: %v", files)
	}
	b, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if lines[0] != "ms,addr,addr_type,rssi,company,tag,payload_hex" || len(lines) != 6 {
		t.Fatalf("csv:\n%s", b)
	}
	if !strings.Contains(string(b), ",0x0183,NEW!,") || !strings.Contains(string(b), ",0x004C,other,") {
		t.Errorf("csv missing tags:\n%s", b)
	}
}

func TestTestBroadcastRefusesNonDisney(t *testing.T) {
	apple := &Seen{HasCompany: true, Company: 0x004C, Mfg: []byte{1, 2, 3}}
	if _, ok := testPayload(apple); ok {
		t.Error("must not replay non-Disney captures")
	}
	ok24 := &Seen{HasCompany: true, Company: beacon.DisneyCompanyID, Mfg: make([]byte, 24)}
	if p, ok := testPayload(ok24); !ok || len(p) != 31 {
		t.Errorf("24-byte payload should be allowed and exactly 31 bytes, got ok=%v len=%d", ok, len(p))
	}
	long := &Seen{HasCompany: true, Company: beacon.DisneyCompanyID, Mfg: make([]byte, 25)}
	if _, ok := testPayload(long); ok {
		t.Error("must not replay oversize payloads")
	}
	short := &Seen{HasCompany: true, Company: beacon.DisneyCompanyID, Mfg: []byte{1}}
	if _, ok := testPayload(short); ok {
		t.Error("must not replay <2 byte payloads")
	}
}

func TestShutdownStopsRadio(t *testing.T) {
	a, fr, _ := newTestApp(t)
	skipIntro(a)
	a.HandleKey(input.KeyDigit1)
	a.HandleKey(input.KeyEnter)
	if err := a.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if fr.advOn {
		t.Error("advertising still on after Shutdown")
	}
}

func TestScanLogCapacity(t *testing.T) {
	l := NewScanLog()
	for i := range maxSeen + 10 {
		l.Add(radio.AdvReport{Data: []byte{3, 0xFF, byte(i), byte(i >> 8)}})
	}
	if len(l.items) != maxSeen || l.Dropped != 10 {
		t.Errorf("items=%d dropped=%d", len(l.items), l.Dropped)
	}
}

// TestScreenshots renders every screen to PNG. Set SHOTS=dir to keep them.
func TestScreenshots(t *testing.T) {
	dir := os.Getenv("SHOTS")
	if dir == "" {
		dir = t.TempDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	a, fr, clock := newTestApp(t)
	c := gfx.NewCanvas(gfx.ScreenW, gfx.ScreenH)
	shot := func(name string) {
		a.Render(c)
		if err := display.SavePNG(filepath.Join(dir, name+".png"), c, 3); err != nil {
			t.Fatal(err)
		}
	}
	*clock = clock.Add(100 * time.Millisecond)
	shot("1a-title")
	a.HandleKey(input.KeyEnter)                    // any key starts the jump
	for i, ms := range []int{300, 500, 400, 300} { // 0.3s, 0.8s, 1.2s, 1.5s into the jump
		*clock = clock.Add(time.Duration(ms) * time.Millisecond)
		shot(fmt.Sprintf("1%c-jump", 'b'+i))
	}
	a.HandleKey(input.KeyEnter)
	a.HandleKey(input.KeyDown)
	a.HandleKey(input.KeyDown)
	a.counts[0] = 2
	a.ScannerEnabled = false // default build: no scanner hint in the footer
	shot("2-menu")
	a.ScannerEnabled = true
	a.HandleKey(input.KeyEnter)
	shot("3-broadcast-stopped")
	a.HandleKey(input.KeyEnter)
	*clock = clock.Add(400 * time.Millisecond)
	shot("4-broadcast-on")
	a.HandleKey(input.KeyBack)
	a.HandleKey(input.KeyScan)
	shot("5-scan-empty")
	rngReports := 0
	for i := range 40 {
		fr.scanCB(radio.SimReport(newTestRand(i), *clock))
		rngReports++
	}
	fr.scanCB(disneyReport([]byte{0x0A, 0x04, 0x0C, 0x02, 0xA6, 0x01}, -58, *clock))
	a.Tick()
	a.HandleKey(input.KeyFilter)
	a.HandleKey(input.KeyFilter)
	shot("6-scan-disney")
	a.HandleKey(input.KeyEnter)
	shot("7-detail")
	a.HandleKey(input.KeyTest)
	shot("8-detail-test")
	a.status, a.statusAt = "BLE: HCI command 0x200A failed: status 0x0C", *clock
	a.screen = ScreenMenu
	shot("9-error")
}

func newTestRand(seed int) *rand.Rand { return rand.New(rand.NewPCG(uint64(seed), 7)) }

func TestLightspeedDeterministicAndDrawn(t *testing.T) {
	for _, u := range []float64{0, 0.2, 0.5, 0.9, 1} {
		a, b := gfx.NewCanvas(gfx.ScreenW, gfx.ScreenH), gfx.NewCanvas(gfx.ScreenW, gfx.ScreenH)
		drawLightspeed(a, u)
		drawLightspeed(b, u)
		lit := 0
		for i, p := range a.Pix {
			if p != b.Pix[i] {
				t.Fatalf("u=%.1f: not deterministic", u)
			}
			if p != 0 {
				lit++
			}
		}
		if lit == 0 {
			t.Errorf("u=%.1f: nothing drawn", u)
		}
	}
}

func TestScanSelectionStaysOnItem(t *testing.T) {
	a, fr, clock := newTestApp(t)
	skipIntro(a)
	a.HandleKey(input.KeyScan)
	for i := range 3 {
		fr.scanCB(disneyReport([]byte{0x0A, 0x04, byte(i), 0x02, 0xA6, 0x01}, -60, *clock))
	}
	a.Tick()
	a.HandleKey(input.KeyDown) // second row
	want := a.visible()[a.selPos]
	for i := 10; i < 14; i++ { // new captures arrive above the cursor
		fr.scanCB(disneyReport([]byte{0x0A, 0x04, byte(i), 0x02, 0xA6, 0x01}, -60, *clock))
	}
	a.Tick()
	if got := a.visible()[a.selPos]; got != want {
		t.Fatalf("highlight moved to a different item after new captures")
	}
	a.HandleKey(input.KeyEnter)
	if a.detail != want {
		t.Error("Enter opened a different item than the one highlighted")
	}
	a.HandleKey(input.KeyBack)
	for a.selPos > 0 { // walk back to the top: it follows the newest capture again
		a.HandleKey(input.KeyUp)
	}
	fr.scanCB(disneyReport([]byte{0x0A, 0x04, 0x63, 0x02, 0xA6, 0x01}, -60, *clock))
	a.Tick()
	if a.selPos != 0 {
		t.Errorf("selPos = %d, want 0 at top", a.selPos)
	}
}

func TestFailedAdvertiseIsStopped(t *testing.T) {
	a, fr, _ := newTestApp(t)
	skipIntro(a)
	fr.failAdv = errors.New("boom")
	fr.advOn = true // pretend the controller was enabled before the command failed
	a.HandleKey(input.KeyDigit1)
	a.HandleKey(input.KeyEnter)
	if fr.advOn || a.broadcasting {
		t.Error("a failed start must leave nothing advertising")
	}
}

func TestScanStartFailureLeavesNoCSV(t *testing.T) {
	a, _, _ := newTestApp(t)
	skipIntro(a)
	a.radio = radio.Unavailable{Err: errors.New("no controller")}
	a.HandleKey(input.KeyScan)
	if a.screen != ScreenMenu {
		t.Error("should stay on the menu")
	}
	if files := mustGlob(t, filepath.Join(a.logDir, "*.csv")); len(files) != 0 {
		t.Errorf("left empty CSV files: %v", files)
	}
}

func TestScannerDisabledByDefault(t *testing.T) {
	fr := &fakeRadio{}
	clock := time.Unix(1_700_000_000, 0)
	a := NewApp(fr, t.TempDir(), func() time.Time { return clock })
	if a.ScannerEnabled {
		t.Fatal("scanner must be off by default")
	}
	skipIntro(a)
	a.HandleKey(input.KeyScan)
	if a.screen != ScreenMenu || fr.scanOn || a.scanning || a.csv != nil {
		t.Errorf("s must do nothing when disabled: screen=%v scanOn=%v", a.screen, fr.scanOn)
	}
	if files := mustGlob(t, filepath.Join(a.logDir, "*")); len(files) != 0 {
		t.Errorf("disabled scanner created files: %v", files)
	}
	c := gfx.NewCanvas(gfx.ScreenW, gfx.ScreenH)
	a.Render(c)
	// Beacons still work.
	a.HandleKey(input.KeyDigit1)
	a.HandleKey(input.KeyEnter)
	if !a.broadcasting || !fr.advOn {
		t.Error("broadcasting must still work with the scanner off")
	}
}

// TestStoreScreenshots writes the store screenshots at the device's native
// 320x170 (a store requirement). Run through "make store-assets".
func TestStoreScreenshots(t *testing.T) {
	dir := os.Getenv("STORE_SHOTS")
	if dir == "" {
		t.Skip("set STORE_SHOTS=dir to write the store screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	clock := time.Unix(1_700_000_000, 0)
	a := NewApp(&fakeRadio{}, t.TempDir(), func() time.Time { return clock }) // scanner off, as shipped
	c := gfx.NewCanvas(gfx.ScreenW, gfx.ScreenH)
	shot := func(n int) {
		a.Render(c)
		if err := display.SavePNG(filepath.Join(dir, fmt.Sprintf("screenshot%02d.png", n)), c, 1); err != nil {
			t.Fatal(err)
		}
	}
	clock = clock.Add(100 * time.Millisecond)
	shot(1) // title
	a.HandleKey(input.KeyEnter)
	clock = clock.Add(1200 * time.Millisecond)
	shot(2) // starfield jump
	a.HandleKey(input.KeyEnter)
	a.HandleKey(input.KeyDown)
	a.HandleKey(input.KeyDown)
	shot(3) // beacon list
	a.HandleKey(input.KeyEnter)
	a.HandleKey(input.KeyEnter)
	clock = clock.Add(400 * time.Millisecond)
	shot(4) // broadcasting
}

func TestHoldEscFromEveryScreen(t *testing.T) {
	clock := time.Unix(0, 0)
	for _, scr := range []Screen{ScreenSplash, ScreenJump, ScreenMenu, ScreenBroadcast, ScreenScan, ScreenDetail} {
		a := NewApp(&fakeRadio{}, t.TempDir(), func() time.Time { return clock })
		a.screen = scr
		a.HandleKey(input.KeyExitWarn)
		if !a.exitHolding || a.screen != scr || a.Quit {
			t.Errorf("screen %d: warning should show without changing screen", scr)
		}
		a.HandleKey(input.KeyExitCancel)
		if a.exitHolding || a.screen != scr || a.Quit {
			t.Errorf("screen %d: cancel should only hide the warning", scr)
		}
		a.HandleKey(input.KeyExitWarn)
		a.HandleKey(input.KeyQuit)
		if !a.Quit {
			t.Errorf("screen %d: full hold should exit", scr)
		}
	}
}

// A refused stop must not pretend the beacon is off: the state stays
// "broadcasting", the error shows, and Back stays put until a stop succeeds.
func TestStopFailureKeepsBroadcasting(t *testing.T) {
	a, fr, _ := newTestApp(t)
	skipIntro(a)
	a.HandleKey(input.KeyEnter) // open beacon 1
	a.HandleKey(input.KeyEnter) // start
	fr.failStop = errors.New("controller busy")
	a.HandleKey(input.KeyBack)
	if a.screen != ScreenBroadcast || !a.broadcasting || !fr.advOn {
		t.Fatalf("after failed stop: screen=%v broadcasting=%v advOn=%v", a.screen, a.broadcasting, fr.advOn)
	}
	if !strings.Contains(a.status, "could not stop broadcast") {
		t.Errorf("status = %q", a.status)
	}
	if err := a.Shutdown(); err == nil {
		t.Error("Shutdown must report the failed stop")
	}
	fr.failStop = nil
	a.HandleKey(input.KeyBack)
	if a.screen != ScreenMenu || a.broadcasting || fr.advOn {
		t.Fatalf("after retry: screen=%v broadcasting=%v advOn=%v", a.screen, a.broadcasting, fr.advOn)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

// A scan-log write error is shown once, logging stops, and scanning goes on.
func TestScanLogWriteErrorShown(t *testing.T) {
	a, fr, _ := newTestApp(t)
	skipIntro(a)
	a.HandleKey(input.KeyScan)
	if a.csv == nil {
		t.Fatal("no csv log opened")
	}
	a.csv.w = bufio.NewWriterSize(failWriter{}, 16) // the first line overflows the buffer
	fr.scanCB(radio.AdvReport{Time: a.now(), Data: []byte{0x02, 0x01, 0x06}})
	a.Tick()
	if a.csv != nil {
		t.Error("logging should stop after a write error")
	}
	if !strings.Contains(a.status, "log: no space left on device") {
		t.Errorf("status = %q", a.status)
	}
	if !a.scanning || len(a.log.items) != 1 {
		t.Errorf("scanning should go on: scanning=%v items=%d", a.scanning, len(a.log.items))
	}
}

func TestIdleScreenStopsRedrawing(t *testing.T) {
	a, _, clock := newTestApp(t)
	for _, s := range []Screen{ScreenSplash, ScreenMenu, ScreenBroadcast} {
		a.goTo(s)
		a.Tick()
		if a.FrameInterval() == 0 {
			t.Fatalf("screen %v is still right after it opened", s)
		}
		*clock = clock.Add(settleAfter)
		a.Tick()
		if d := a.FrameInterval(); d != 0 {
			t.Fatalf("screen %v still redraws every %v when idle", s, d)
		}
		a.HandleKey(input.KeyExitCancel) // any key wakes it
		if a.FrameInterval() == 0 {
			t.Fatal("a key press did not wake the screen")
		}
	}
	a.toggleBroadcast()
	*clock = clock.Add(time.Hour)
	a.Tick()
	if a.FrameInterval() != SlowFrame {
		t.Fatal("a broadcast must keep ticking, slowly")
	}
}

func TestPauseStopsBroadcast(t *testing.T) {
	a, fr, _ := newTestApp(t)
	a.openBeacon(2)
	a.toggleBroadcast()
	a.Pause()
	if fr.advOn || a.OnAir() {
		t.Fatal("still on the air behind another app")
	}
	a.Resume()
	if fr.advOn || a.status == "" {
		t.Fatal("resume must not restart the broadcast, and must say it stopped")
	}

	a.goTo(ScreenMenu)
	a.openScan()
	a.Pause()
	if fr.scanOn {
		t.Fatal("still scanning behind another app")
	}
	a.Resume()
	if !fr.scanOn {
		t.Fatal("the scan did not go on after resume")
	}
}

// leaseRadio is a radio that needs KeepAlive, like the helper.
type leaseRadio struct {
	fakeRadio
	pings int
	fail  error
}

func (l *leaseRadio) KeepAlive() error { l.pings++; return l.fail }

func TestKeepAlive(t *testing.T) {
	r := &leaseRadio{}
	clock := time.Unix(1_700_000_000, 0)
	a := NewApp(r, t.TempDir(), func() time.Time { return clock })
	a.openBeacon(0)
	tick := func() {
		clock = clock.Add(SlowFrame)
		a.Tick()
	}
	tick()
	a.toggleBroadcast()
	for range 30 { // 3 s
		tick()
	}
	if r.pings != 3 {
		t.Fatalf("%d pings in 3 s", r.pings)
	}
	r.fail = errors.New("gone")
	for range 11 {
		tick()
	}
	if a.OnAir() || a.status == "" {
		t.Fatal("a broadcast the helper ended still shows as on the air")
	}
}

func TestBackOnMenuCallsRootBack(t *testing.T) {
	a, _, _ := newTestApp(t)
	skipIntro(a)
	n := 0
	a.RootBack = func() { n++ }
	a.HandleKey(input.KeyBack)
	if n != 1 || a.screen != ScreenMenu || a.Quit {
		t.Fatal("Back on the menu should only call RootBack")
	}
}
