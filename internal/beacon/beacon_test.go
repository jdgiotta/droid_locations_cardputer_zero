package beacon

import (
	"bytes"
	"testing"
)

func TestBeaconTable(t *testing.T) {
	if len(Beacons) != 9 {
		t.Fatalf("want 9 beacons, got %d", len(Beacons))
	}
	seen := map[string]bool{}
	for _, b := range Beacons {
		if len(b.Adv) != 13 {
			t.Errorf("%s: adv len %d, want 13", b.Name, len(b.Adv))
		}
		if !bytes.HasPrefix(b.Adv, []byte{0x02, 0x01, 0x06, 0x09, 0xFF, 0x83, 0x01}) {
			t.Errorf("%s: unexpected header % X", b.Name, b.Adv[:7])
		}
		c, m, ok := FindMfg(b.Adv)
		if !ok || c != DisneyCompanyID || len(m) != 6 {
			t.Errorf("%s: FindMfg = %04X % X %v", b.Name, c, m, ok)
		}
		if seen[string(b.Adv)] {
			t.Errorf("%s: duplicate payload", b.Name)
		}
		seen[string(b.Adv)] = true
		if Classify(c, m) != TagKnown {
			t.Errorf("%s should Classify as KNOWN", b.Name)
		}
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		c   uint16
		m   []byte
		tag Tag
	}{
		{0x004C, []byte{1, 2, 3}, TagOther},
		{DisneyCompanyID, []byte{0x0A, 0x04, 0x0C, 0x02, 0xA6, 0x01}, TagNew},
		{DisneyCompanyID, []byte{0x03, 0x04, 0x44, 0x81, 0x02, 0x02}, TagDroid},
		{DisneyCompanyID, []byte{0x0A, 0x04, 0x01, 0x02, 0xA6, 0x01}, TagKnown},
	}
	for _, c := range cases {
		if got := Classify(c.c, c.m); got != c.tag {
			t.Errorf("Classify(%04X % X) = %v, want %v", c.c, c.m, got, c.tag)
		}
	}
}

func TestParseADBounds(t *testing.T) {
	// truncated element must not panic or read past the end
	for _, p := range [][]byte{nil, {0}, {5, 0xFF}, {2, 1, 6, 9, 0xFF, 0x83}, {0xFF}} {
		_ = ParseAD(p)
		_, _, _ = FindMfg(p)
	}
}
