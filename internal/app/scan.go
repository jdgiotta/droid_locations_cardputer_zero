package app

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"droidbeacon/internal/beacon"
	"droidbeacon/internal/radio"
)

const maxSeen = 500

// Seen is one distinct advertisement payload observed by the scanner. Payloads
// are de-duplicated by their full bytes, not by address, because phones and
// beacons rotate private addresses constantly.
type Seen struct {
	First, Last time.Time
	Addr        [6]byte
	AddrType    byte
	RSSI        int8 // latest
	RSSIMax     int8
	Company     uint16
	HasCompany  bool
	Mfg         []byte // manufacturer data after the company ID
	Data        []byte // full advertising payload
	Tag         beacon.Tag
	Count       int
}

func fmtAddr(a [6]byte) string {
	return fmt.Sprintf("%02X:%02X:%02X:%02X:%02X:%02X", a[5], a[4], a[3], a[2], a[1], a[0])
}

func hexBytes(b []byte) string { return strings.ToUpper(hex.EncodeToString(b)) }

// Filter selects which captured items the scan list shows.
type Filter int

const (
	FilterAll Filter = iota
	FilterQuiet
	FilterDisney
	filterCount
)

func (f Filter) String() string {
	return [...]string{"all", "hide noise", "Disney only"}[f]
}

func (f Filter) allows(s *Seen) bool {
	switch f {
	case FilterQuiet:
		return !(s.HasCompany && beacon.NoiseCompany(s.Company))
	case FilterDisney:
		return s.HasCompany && s.Company == beacon.DisneyCompanyID
	}
	return true
}

// ScanLog is the in-memory capture list.
type ScanLog struct {
	items   []*Seen
	byKey   map[string]*Seen
	Dropped int // distinct payloads not stored because the list was full
	Total   int // advertisements received
}

func NewScanLog() *ScanLog { return &ScanLog{byKey: map[string]*Seen{}} }

func (l *ScanLog) Clear() {
	l.items = nil
	l.byKey = map[string]*Seen{}
	l.Dropped, l.Total = 0, 0
}

// Add records a report and returns the entry plus whether it is new.
func (l *ScanLog) Add(r radio.AdvReport) (s *Seen, isNew bool) {
	l.Total++
	key := string(r.Data)
	if s = l.byKey[key]; s != nil {
		s.Count++
		s.Last = r.Time
		s.RSSI = r.RSSI
		if r.RSSI > s.RSSIMax {
			s.RSSIMax = r.RSSI
		}
		s.Addr, s.AddrType = r.Addr, r.AddrType
		return s, false
	}
	if len(l.items) >= maxSeen {
		l.Dropped++
		return nil, false
	}
	company, mfg, has := beacon.FindMfg(r.Data)
	s = &Seen{
		First: r.Time, Last: r.Time, Addr: r.Addr, AddrType: r.AddrType,
		RSSI: r.RSSI, RSSIMax: r.RSSI,
		Company: company, HasCompany: has, Mfg: mfg, Data: r.Data,
		Tag: beacon.TagOther, Count: 1,
	}
	if has {
		s.Tag = beacon.Classify(company, mfg)
	}
	l.items = append(l.items, s)
	l.byKey[key] = s
	return s, true
}

// View returns the filtered entries, newest first.
func (l *ScanLog) View(f Filter) []*Seen {
	out := make([]*Seen, 0, len(l.items))
	for i := len(l.items) - 1; i >= 0; i-- {
		if f.allows(l.items[i]) {
			out = append(out, l.items[i])
		}
	}
	return out
}

// ---------------------------------------------------------------- CSV log

// csvLog appends every received advertisement to ble_scan_NNN.csv.
type csvLog struct {
	f     *os.File
	w     *bufio.Writer
	start time.Time
	path  string
}

func openCSVLog(dir string, start time.Time) (*csvLog, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	var path string
	for n := 1; n < 10000; n++ {
		path = filepath.Join(dir, fmt.Sprintf("ble_scan_%03d.csv", n))
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			if os.IsExist(err) {
				continue
			}
			return nil, err
		}
		l := &csvLog{f: f, w: bufio.NewWriter(f), start: start, path: path}
		if _, err := fmt.Fprintln(l.w, "ms,addr,addr_type,rssi,company,tag,payload_hex"); err != nil {
			_ = f.Close()
			return nil, err
		}
		return l, nil
	}
	return nil, fmt.Errorf("no free ble_scan_NNN.csv name in %s", dir)
}

// Write appends one report. Errors from the buffered writer are sticky, so
// the first one also comes back from every later Write, Flush and Close.
func (l *csvLog) Write(r radio.AdvReport) error {
	if l == nil {
		return nil
	}
	company, tag := "", beacon.TagOther
	if c, mfg, has := beacon.FindMfg(r.Data); has {
		company, tag = beacon.Hex4(c), beacon.Classify(c, mfg)
	}
	_, err := fmt.Fprintf(l.w, "%d,%s,%d,%d,%s,%s,%s\n",
		r.Time.Sub(l.start).Milliseconds(), fmtAddr(r.Addr), r.AddrType, r.RSSI, company, tag, hexBytes(r.Data))
	return err
}

func (l *csvLog) Flush() error {
	if l == nil {
		return nil
	}
	return l.w.Flush()
}

func (l *csvLog) Close() error {
	if l == nil {
		return nil
	}
	return errors.Join(l.w.Flush(), l.f.Close())
}
