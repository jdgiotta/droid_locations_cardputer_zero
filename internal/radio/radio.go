// Package radio is the BLE side of the app: an advertiser and a scanner behind
// one interface, with an HCI implementation and a simulator for development.
package radio

import (
	crand "crypto/rand"
	"droidbeacon/internal/beacon"
	"droidbeacon/internal/hci"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"sync"
	"time"
)

// AdvReport is one received LE advertising report.
type AdvReport = hci.AdvReport

// Radio is the BLE side of the app: one non-connectable advertiser and one
// scanner. Most controllers cannot do both at once, so the app only ever runs
// one of them at a time.
type Radio interface {
	StartAdvertising(adv []byte) error
	StopAdvertising() error
	StartScan(active bool, cb func(AdvReport)) error
	StopScan() error
	Name() string
	Close() error
}

// ---------------------------------------------------------------- HCI radio

type HCI struct {
	h    *hci.Conn
	name string

	// What this process switched on. On the shared channel other programs use
	// the controller too, so only our own advertising and scanning is stopped.
	adv, scan bool
}

func NewHCI(dev int, user bool) (*HCI, error) {
	h, err := hci.Open(dev, user)
	if err != nil {
		return nil, err
	}
	ch := "shared"
	if user {
		ch = "exclusive"
	}
	return &HCI{h: h, name: fmt.Sprintf("hci%d (%s)", dev, ch)}, nil
}

func (r *HCI) Name() string { return r.name }

func (r *HCI) StartAdvertising(adv []byte) error {
	if len(adv) == 0 || len(adv) > 31 {
		return fmt.Errorf("advertising payload must be 1-31 bytes, got %d", len(adv))
	}
	_ = r.ForceStopAdvertising() // the address and parameters can only change while disabled

	if err := r.setRandomAddr(); err != nil {
		return err
	}

	p := make([]byte, 15)
	binary.LittleEndian.PutUint16(p[0:], 0x00A0) // 100 ms (0.625 ms units)
	binary.LittleEndian.PutUint16(p[2:], 0x00F0) // 150 ms
	p[4] = 0x03                                  // ADV_NONCONN_IND
	p[5] = 0x01                                  // own address type: random
	p[13] = 0x07                                 // channels 37, 38, 39
	if _, err := r.h.Cmd(hci.OpLESetAdvParams, p); err != nil {
		return err
	}
	data := make([]byte, 32)
	data[0] = byte(len(adv))
	copy(data[1:], adv)
	if _, err := r.h.Cmd(hci.OpLESetAdvData, data); err != nil {
		return err
	}
	r.adv = true // even if this fails or times out, it may be on
	_, err := r.h.Cmd(hci.OpLESetAdvEnable, []byte{1})
	return err
}

// setRandomAddr gives the controller a fresh random static address, used as
// the own address for advertising and active scanning so the adapter's real
// MAC never goes on the air. There is deliberately no fallback to the public
// address: failing is better than leaking it. It must be called while
// advertising and scanning are both off.
func (r *HCI) setRandomAddr() error {
	var addr [6]byte
	if _, err := crand.Read(addr[:]); err != nil {
		return err
	}
	addr[5] |= 0xC0 // static random: top two bits of the MSB set
	if _, err := r.h.Cmd(hci.OpLESetRandomAddr, addr[:]); err != nil {
		if hci.IsStatus(err, 0x0C) {
			// Command disallowed: something else is advertising or scanning on
			// this controller (only possible on the shared raw channel).
			return fmt.Errorf("cannot set random address (controller busy, is bluetoothd scanning?): %w", err)
		}
		return fmt.Errorf("cannot set random address: %w", err)
	}
	return nil
}

// StopAdvertising stops what StartAdvertising started.
func (r *HCI) StopAdvertising() error {
	if !r.adv {
		return nil
	}
	return r.ForceStopAdvertising()
}

// ForceStopAdvertising switches advertising off no matter who started it.
func (r *HCI) ForceStopAdvertising() error {
	_, err := r.h.Cmd(hci.OpLESetAdvEnable, []byte{0})
	if hci.IsStatus(err, 0x0C) { // already disabled
		err = nil
	}
	if err == nil {
		r.adv = false
	}
	return err
}

func (r *HCI) StartScan(active bool, cb func(AdvReport)) error {
	_ = r.forceStopScan()
	r.h.SetAdvHandler(cb)
	p := make([]byte, 7)
	if active {
		// Active scanning transmits SCAN_REQs carrying our own address, so use
		// a random one. Passive scanning transmits nothing and needs none.
		if err := r.setRandomAddr(); err != nil {
			r.h.SetAdvHandler(nil)
			return err
		}
		p[0] = 1
		p[5] = 0x01 // own address type: random
	}
	binary.LittleEndian.PutUint16(p[1:], 0x0030) // interval 30 ms
	binary.LittleEndian.PutUint16(p[3:], 0x0030) // window 30 ms (100% duty)
	// p[6] filter policy = accept all
	if _, err := r.h.Cmd(hci.OpLESetScanParams, p); err != nil {
		return err
	}
	r.scan = true
	_, err := r.h.Cmd(hci.OpLESetScanEnable, []byte{1, 0}) // filter_duplicates = off
	return err
}

func (r *HCI) StopScan() error {
	if !r.scan {
		return nil
	}
	return r.forceStopScan()
}

func (r *HCI) forceStopScan() error {
	_, err := r.h.Cmd(hci.OpLESetScanEnable, []byte{0, 0})
	r.h.SetAdvHandler(nil)
	if hci.IsStatus(err, 0x0C) {
		err = nil
	}
	if err == nil {
		r.scan = false
	}
	return err
}

func (r *HCI) Close() error {
	_ = r.StopAdvertising()
	_ = r.StopScan()
	return r.h.Close()
}

// ----------------------------------------------------------- unavailable

// Unavailable is used when the controller cannot be opened. The UI still runs and
// shows the error when a radio action is attempted.
type Unavailable struct{ Err error }

func (r Unavailable) Name() string                          { return "no radio" }
func (r Unavailable) StartAdvertising([]byte) error         { return r.Err }
func (r Unavailable) StopAdvertising() error                { return nil }
func (r Unavailable) StartScan(bool, func(AdvReport)) error { return r.Err }
func (r Unavailable) StopScan() error                       { return nil }
func (r Unavailable) Close() error                          { return nil }

// ------------------------------------------------------------- simulator

// Sim fakes a radio for developing the UI off-device: advertising is
// logged, and scanning produces a stream of synthetic reports (Apple noise,
// known and unknown Disney beacons, a droid personality chip).
type Sim struct {
	mu   sync.Mutex
	stop chan struct{}
	Log  func(string)
}

func (s *Sim) Name() string { return "simulator" }

func (s *Sim) logf(f string, a ...any) {
	if s.Log != nil {
		s.Log(fmt.Sprintf(f, a...))
	}
}

func (s *Sim) StartAdvertising(adv []byte) error {
	s.logf("sim: advertising % X", adv)
	return nil
}
func (s *Sim) StopAdvertising() error { s.logf("sim: advertising stopped"); return nil }

func (s *Sim) StartScan(active bool, cb func(AdvReport)) error {
	_ = s.StopScan()
	stop := make(chan struct{})
	s.mu.Lock()
	s.stop = stop
	s.mu.Unlock()
	go func() {
		rng := rand.New(rand.NewPCG(1, 2))
		t := time.NewTicker(120 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-t.C:
				cb(SimReport(rng, now))
			}
		}
	}()
	return nil
}

func (s *Sim) StopScan() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop != nil {
		close(s.stop)
		s.stop = nil
	}
	return nil
}

func (s *Sim) Close() error { return s.StopScan() }

func SimReport(rng *rand.Rand, now time.Time) AdvReport {
	mfg := func(company uint16, body ...byte) []byte {
		d := []byte{0x02, 0x01, 0x06, byte(len(body) + 3), 0xFF, byte(company), byte(company >> 8)}
		return append(d, body...)
	}
	var data []byte
	switch rng.IntN(10) {
	case 0, 1, 2, 3:
		data = mfg(0x004C, 0x10, 0x05, byte(rng.IntN(4)), 0x18, 0x7A, 0x11)
	case 4:
		data = mfg(0x0006, 0x01, 0x09, 0x20, 0x02, byte(rng.IntN(3)))
	case 5, 6:
		b := beacon.Beacons[rng.IntN(len(beacon.Beacons))]
		_, m, _ := beacon.FindMfg(b.Adv)
		data = mfg(beacon.DisneyCompanyID, m...)
	case 7:
		data = mfg(beacon.DisneyCompanyID, 0x0A, 0x04, 0x0C, 0x02, 0xA6, 0x01) // not in the table
	case 8:
		data = mfg(beacon.DisneyCompanyID, 0x03, 0x04, 0x44, 0x81, byte(1+rng.IntN(3)), 0x02)
	default:
		data = []byte{0x02, 0x01, 0x06, 0x03, 0x03, 0x0F, 0x18}
	}
	r := AdvReport{Time: now, AddrType: 1, RSSI: int8(-45 - rng.IntN(45)), Data: data}
	for i := range r.Addr {
		r.Addr[i] = byte(rng.IntN(256))
	}
	r.Addr[5] |= 0xC0
	return r
}
