package hci

import (
	"bytes"
	"testing"
	"time"
)

func TestParseAdvReports(t *testing.T) {
	// 2 reports: [evt addrtype addr(6) len data rssi]...
	body := []byte{2,
		0x03, 0x01, 1, 2, 3, 4, 5, 0xC6, 3, 0x02, 0x01, 0x06, 0xD0,
		0x00, 0x00, 9, 8, 7, 6, 5, 4, 0, 0xC8}
	got := parseAdvReports(body, time.Unix(0, 0))
	if len(got) != 2 {
		t.Fatalf("got %d reports", len(got))
	}
	if got[0].RSSI != -48 || !bytes.Equal(got[0].Data, []byte{2, 1, 6}) || got[0].Addr[5] != 0xC6 {
		t.Errorf("report 0 = %+v", got[0])
	}
	if got[1].RSSI != -56 || len(got[1].Data) != 0 {
		t.Errorf("report 1 = %+v", got[1])
	}
	// truncated: claims 3 bytes of data but body ends early
	if r := parseAdvReports([]byte{1, 0, 0, 1, 2, 3, 4, 5, 6, 3, 1}, time.Now()); len(r) != 0 {
		t.Errorf("truncated report was accepted: %+v", r)
	}
}

func TestCmdFailsFastWhenReaderExited(t *testing.T) {
	c := &Conn{resp: make(chan hciResp, 1), done: make(chan struct{})}
	close(c.done)
	start := time.Now()
	if _, err := c.Cmd(OpReset, nil); err == nil || time.Since(start) > 500*time.Millisecond {
		t.Errorf("want an immediate error, got %v after %v", err, time.Since(start))
	}
}
