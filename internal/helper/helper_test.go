package helper

import (
	"bytes"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"droidbeacon/internal/beacon"
	"droidbeacon/internal/radio"
)

type fakeRadio struct {
	mu   sync.Mutex
	on   []byte
	open int
	fail error

	slow      time.Duration // StartAdvertising takes this long
	stopFails int           // StopAdvertising fails this many times
}

func (f *fakeRadio) StartAdvertising(p []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	time.Sleep(f.slow)
	f.on = p
	return f.fail
}
func (f *fakeRadio) StopAdvertising() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stopFails > 0 {
		f.stopFails--
		return errors.New("controller refused")
	}
	f.on = nil
	return nil
}
func (f *fakeRadio) StartScan(bool, func(radio.AdvReport)) error { return nil }
func (f *fakeRadio) StopScan() error                             { return nil }
func (f *fakeRadio) Name() string                                { return "fake" }
func (f *fakeRadio) Close() error                                { f.mu.Lock(); f.open--; f.mu.Unlock(); return nil }
func (f *fakeRadio) state() ([]byte, int)                        { f.mu.Lock(); defer f.mu.Unlock(); return f.on, f.open }

func (f *fakeRadio) waitOff(t *testing.T, why string) {
	t.Helper()
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if on, open := f.state(); on == nil && open == 0 {
			return
		}
	}
	t.Fatalf("%s: still on the air", why)
}

func startServer(t *testing.T, lease, idle time.Duration) (*fakeRadio, string, chan error, *net.UnixListener) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "h.sock")
	l, err := net.ListenUnix("unixpacket", &net.UnixAddr{Name: path, Net: "unixpacket"})
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeRadio{}
	s := &Server{Lease: lease, Idle: idle, Open: func() (radio.Radio, error) {
		f.mu.Lock()
		f.open++
		f.mu.Unlock()
		return f, nil
	}}
	done := make(chan error, 1)
	go func() { done <- s.Serve(l) }()
	t.Cleanup(func() { l.Close() })
	return f, path, done, l
}

func TestBroadcastRoundTrip(t *testing.T) {
	f, path, _, _ := startServer(t, time.Second, time.Minute)
	c := &Client{Path: path}
	for _, b := range beacon.Beacons { // switching straight from one to the next works too
		if err := c.StartAdvertising(b.Adv); err != nil {
			t.Fatal(b.Name, err)
		}
		if on, _ := f.state(); !bytes.Equal(on, b.Adv) {
			t.Fatalf("%s: on air % X", b.Name, on)
		}
		if err := c.KeepAlive(); err != nil {
			t.Fatal(err)
		}
	}
	c.StopAdvertising()
	f.waitOff(t, "stop")
}

func TestClientKilledStopsBroadcast(t *testing.T) {
	f, path, _, _ := startServer(t, time.Minute, time.Minute)
	c := &Client{Path: path}
	if err := c.StartAdvertising(beacon.Beacons[0].Adv); err != nil {
		t.Fatal(err)
	}
	c.c.Close() // what the kernel does when the app is killed
	f.waitOff(t, "killed client")
}

func TestFrozenClientStopsBroadcast(t *testing.T) {
	f, path, _, _ := startServer(t, 80*time.Millisecond, time.Minute)
	c := &Client{Path: path}
	if err := c.StartAdvertising(beacon.Beacons[0].Adv); err != nil {
		t.Fatal(err)
	}
	f.waitOff(t, "silent client")
	if err := c.KeepAlive(); err == nil {
		t.Fatal("KeepAlive must report that the broadcast ended")
	}
	if err := c.StartAdvertising(beacon.Beacons[1].Adv); err != nil {
		t.Fatal("restart after a freeze:", err)
	}
}

func TestSecondClientIsRefused(t *testing.T) {
	f, path, _, _ := startServer(t, time.Minute, time.Minute)
	a, b := &Client{Path: path}, &Client{Path: path}
	if err := a.StartAdvertising(beacon.Beacons[0].Adv); err != nil {
		t.Fatal(err)
	}
	if err := b.StartAdvertising(beacon.Beacons[1].Adv); err == nil || !strings.Contains(err.Error(), "another app") {
		t.Fatalf("got %v", err)
	}
	if on, _ := f.state(); !bytes.Equal(on, beacon.Beacons[0].Adv) {
		t.Fatal("the refused client changed the broadcast")
	}
}

func TestOnlyTableBeacons(t *testing.T) {
	f, path, _, _ := startServer(t, time.Second, time.Minute)
	c, err := net.Dial("unixpacket", path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	buf := make([]byte, 256)
	for _, m := range []string{"start 9", "start -1", "start", "start 1 2", "raw 0201", "stop now", "\x00", strings.Repeat("x", 500)} {
		if _, err := c.Write([]byte(m)); err != nil {
			t.Fatal(m, err)
		}
		n, err := c.Read(buf)
		if err != nil || !strings.HasPrefix(string(buf[:n]), "error") {
			t.Errorf("%.20q -> %q %v", m, buf[:n], err)
		}
	}
	if on, _ := f.state(); on != nil {
		t.Fatal("something went on the air")
	}
	if err := (&Client{Path: path}).StartAdvertising([]byte{1, 2, 3}); err == nil {
		t.Fatal("client accepted a payload that is not in the table")
	}
}

func TestRadioErrorReachesTheApp(t *testing.T) {
	f, path, _, _ := startServer(t, time.Second, time.Minute)
	f.fail = errors.New("Bluetooth is off")
	if err := (&Client{Path: path}).StartAdvertising(beacon.Beacons[0].Adv); err == nil || err.Error() != "Bluetooth is off" {
		t.Fatalf("got %v", err)
	}
	f.waitOff(t, "failed start")
}

func TestIdleExitAndShutdown(t *testing.T) {
	f, path, done, _ := startServer(t, time.Minute, 60*time.Millisecond)
	c := &Client{Path: path}
	if err := c.StartAdvertising(beacon.Beacons[0].Adv); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		t.Fatal("exited while broadcasting")
	case <-time.After(200 * time.Millisecond):
	}
	c.StopAdvertising()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("did not exit when idle")
	}

	f, path, done, l := startServer(t, time.Minute, time.Minute)
	if err := (&Client{Path: path}).StartAdvertising(beacon.Beacons[0].Adv); err != nil {
		t.Fatal(err)
	}
	l.Close() // SIGTERM
	<-done
	f.waitOff(t, "shutdown")
}

func TestHelperMissing(t *testing.T) {
	if err := (&Client{Path: "/nonexistent"}).StartAdvertising(beacon.Beacons[0].Adv); err == nil {
		t.Fatal("want an error")
	}
}

func TestRefusedStopIsReportedAndCanBeRetried(t *testing.T) {
	f, path, done, _ := startServer(t, time.Minute, time.Minute)
	c := &Client{Path: path}
	if err := c.StartAdvertising(beacon.Beacons[0].Adv); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.stopFails = 1
	f.mu.Unlock()
	if err := c.StopAdvertising(); err == nil || err.Error() != "controller refused" {
		t.Fatalf("a refused stop was reported as %v", err)
	}
	if err := c.KeepAlive(); err != nil {
		t.Fatal("the broadcast must stay the client's after a refused stop:", err)
	}
	if err := c.StopAdvertising(); err != nil {
		t.Fatal("retry:", err)
	}
	f.waitOff(t, "retry")
	select {
	case err := <-done:
		t.Fatal("the helper ended:", err)
	default:
	}
}

func TestStuckBroadcastEndsTheHelperWithAnError(t *testing.T) {
	f, path, done, _ := startServer(t, time.Minute, time.Minute)
	c := &Client{Path: path}
	if err := c.StartAdvertising(beacon.Beacons[0].Adv); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.stopFails = 100
	f.mu.Unlock()
	c.Abandon()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("the helper must fail, so that systemd runs the cleanup")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the helper kept running with a beacon stuck on the air")
	}
}

func TestStartSlowerThanTheLease(t *testing.T) {
	f, path, _, _ := startServer(t, 100*time.Millisecond, time.Minute)
	f.slow = 250 * time.Millisecond
	c := &Client{Path: path}
	if err := c.StartAdvertising(beacon.Beacons[0].Adv); err != nil {
		t.Fatal(err)
	}
	if err := c.KeepAlive(); err != nil {
		t.Fatal(err)
	}
}
