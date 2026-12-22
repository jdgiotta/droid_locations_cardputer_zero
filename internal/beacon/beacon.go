// Package beacon holds the Galaxy's Edge beacon table and helpers for parsing
// and classifying BLE advertising payloads.
package beacon

import "bytes"

// Beacon is one Galaxy's Edge location beacon. Adv is the COMPLETE raw
// advertising payload (Flags AD + Manufacturer Specific Data AD), sent to the
// controller exactly as written, so the Flags bytes (02 01 06) stay in the
// table. Same table as the Flipper Zero and Cardputer ADV builds.
//
// Source: public "Galaxy's Edge Research" spreadsheet. Manufacturer ID 0x0183
// (little-endian 0x83 0x01) + 6 payload bytes.
type Beacon struct {
	Name string
	Adv  []byte
}

const DisneyCompanyID = 0x0183

var Beacons = []Beacon{
	{"Marketplace/Outdoors", []byte{0x02, 0x01, 0x06, 0x09, 0xFF, 0x83, 0x01, 0x0A, 0x04, 0x01, 0x02, 0xA6, 0x01}},
	{"Behind Droid Depot", []byte{0x02, 0x01, 0x06, 0x09, 0xFF, 0x83, 0x01, 0x0A, 0x04, 0x02, 0x02, 0xA6, 0x01}},
	{"Resistance", []byte{0x02, 0x01, 0x06, 0x09, 0xFF, 0x83, 0x01, 0x0A, 0x04, 0x03, 0x02, 0xA6, 0x01}},
	// sheet: may be an alarm beacon
	{"Oga's (unconfirmed)", []byte{0x02, 0x01, 0x06, 0x09, 0xFF, 0x83, 0x01, 0x0A, 0x04, 0x05, 0x02, 0xA6, 0x01}},
	{"Dok-Ondar's", []byte{0x02, 0x01, 0x06, 0x09, 0xFF, 0x83, 0x01, 0x0A, 0x04, 0x06, 0x02, 0xA6, 0x01}},
	{"First Order", []byte{0x02, 0x01, 0x06, 0x09, 0xFF, 0x83, 0x01, 0x0A, 0x04, 0x07, 0x02, 0xA6, 0x01}},
	{"Droid Depot", []byte{0x02, 0x01, 0x06, 0x09, 0xFF, 0x83, 0x01, 0x0A, 0x04, 0x03, 0x18, 0xBA, 0x01}},
	{"Marketplace (WDW)", []byte{0x02, 0x01, 0x06, 0x09, 0xFF, 0x83, 0x01, 0x0A, 0x04, 0x06, 0x18, 0xBA, 0x01}},
	// sheet: may be the droid detector
	{"Oga's Entrance", []byte{0x02, 0x01, 0x06, 0x09, 0xFF, 0x83, 0x01, 0x0A, 0x04, 0x05, 0xFF, 0xA6, 0x01}},
}

// ADStruct is one length/type/data element of an advertising payload.
type ADStruct struct {
	Type byte
	Data []byte
}

// ParseAD splits an advertising payload into its AD structures. It stops at
// the first zero-length or truncated element rather than reading past the end.
func ParseAD(p []byte) []ADStruct {
	var out []ADStruct
	for i := 0; i < len(p); {
		l := int(p[i])
		if l == 0 || i+l >= len(p) {
			break
		}
		out = append(out, ADStruct{Type: p[i+1], Data: p[i+2 : i+1+l]})
		i += 1 + l
	}
	return out
}

// FindMfg returns the company ID and manufacturer data (after the company ID)
// from the first Manufacturer Specific Data AD structure.
func FindMfg(p []byte) (company uint16, data []byte, ok bool) {
	for _, ad := range ParseAD(p) {
		if ad.Type == 0xFF && len(ad.Data) >= 2 {
			return uint16(ad.Data[0]) | uint16(ad.Data[1])<<8, ad.Data[2:], true
		}
	}
	return 0, nil, false
}

// Tag classifies a captured advertisement for the scanner.
type Tag int

const (
	TagOther Tag = iota // anything else
	TagKnown            // Disney 0x0183 payload that is in the table
	TagNew              // Disney 0x0183 payload that is NOT in the table
	TagDroid            // Disney personality-chip beacon (03 04 44 81 yy zz)
)

func (t Tag) String() string {
	switch t {
	case TagKnown:
		return "KNOWN"
	case TagNew:
		return "NEW!"
	case TagDroid:
		return "DROID"
	}
	return "other"
}

// Classify tags an advertisement by its manufacturer data.
func Classify(company uint16, mfg []byte) Tag {
	if company != DisneyCompanyID {
		return TagOther
	}
	if len(mfg) >= 4 && mfg[0] == 0x03 && mfg[1] == 0x04 && mfg[2] == 0x44 && mfg[3] == 0x81 {
		return TagDroid
	}
	for _, b := range Beacons {
		if _, m, ok := FindMfg(b.Adv); ok && bytes.Equal(m, mfg) {
			return TagKnown
		}
	}
	return TagNew
}

// NoiseCompany reports whether a company ID is ubiquitous consumer noise
// (Apple, Microsoft, Google, Samsung).
func NoiseCompany(c uint16) bool {
	switch c {
	case 0x004C, 0x0006, 0x00E0, 0x0075:
		return true
	}
	return false
}

func CompanyName(c uint16, has bool) string {
	if !has {
		return "-"
	}
	switch c {
	case DisneyCompanyID:
		return "Disney"
	case 0x004C:
		return "Apple"
	case 0x0006:
		return "Microsoft"
	case 0x00E0:
		return "Google"
	case 0x0075:
		return "Samsung"
	}
	return Hex4(c)
}

func Hex4(c uint16) string {
	const d = "0123456789ABCDEF"
	return string([]byte{'0', 'x', d[c>>12&15], d[c>>8&15], d[c>>4&15], d[c&15]})
}
