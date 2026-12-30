// Package input turns the Cardputer Zero keyboard (evdev) or a terminal into
// app-level key presses.
package input

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// Key is an app-level key press.
type Key int

const (
	KeyNone Key = iota
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyEnter
	KeyBack
	KeyQuit
	KeyScan
	KeyFilter
	KeyActive
	KeyClear
	KeyTest
	// KeyExitWarn and KeyExitCancel come from holding Esc (see holdToQuit):
	// the hold has reached ExitWarnAfter, or it was let go before ExitAfter.
	KeyExitWarn
	KeyExitCancel
	KeyDigit1   // KeyDigit1...KeyDigit1+8 are the number keys 1-9
	keyDigitEnd = KeyDigit1 + 9
)

// Digit returns 0-8 for the number keys 1-9, or -1.
func (k Key) Digit() int {
	if k >= KeyDigit1 && k < keyDigitEnd {
		return int(k - KeyDigit1)
	}
	return -1
}

// Linux input-event-codes used by the default map.
const (
	kEsc, kBackspace, kEnter = 1, 14, 28
	k1, k9                   = 2, 10
	kQ                       = 16
	kA, kS, kF, kB, kC       = 30, 31, 33, 48, 46
	kSemicolon, kGrave       = 39, 41
	kComma, kDot, kSlash     = 51, 52, 53
	kKPEnter                 = 96
	kUp, kLeft, kRight, kDn  = 103, 105, 106, 108
)

// DefaultKeymap maps Linux key codes to app keys. The arrow keys work as-is;
// ';', '.', ',', and '/' are also accepted as up/down/left/right to match the original
// Cardputer layout. Override with -keymap (see ParseKeymap).
func DefaultKeymap() map[uint16]Key {
	m := map[uint16]Key{
		kUp: KeyUp, kDn: KeyDown, kLeft: KeyLeft, kRight: KeyRight,
		kSemicolon: KeyUp, kDot: KeyDown, kComma: KeyLeft, kSlash: KeyRight,
		kEnter: KeyEnter, kKPEnter: KeyEnter,
		kBackspace: KeyBack, kEsc: KeyBack, kGrave: KeyBack,
		kQ: KeyQuit,
		kS: KeyScan, kF: KeyFilter, kA: KeyActive, kC: KeyClear, kB: KeyTest,
	}
	for i := range 9 {
		m[uint16(k1+i)] = KeyDigit1 + Key(i)
	}
	return m
}

var keyNames = map[string]Key{
	"up": KeyUp, "down": KeyDown, "left": KeyLeft, "right": KeyRight,
	"enter": KeyEnter, "back": KeyBack, "quit": KeyQuit, "scan": KeyScan,
	"filter": KeyFilter, "active": KeyActive, "clear": KeyClear, "test": KeyTest,
}

// ParseKeymap applies overrides like "up=103,down=108,back=14" on top of the
// default map. Names: up down left right enter back quit scan filter active
// clear test. Codes are Linux KEY_* numbers (see -probe-keys).
func ParseKeymap(spec string, m map[uint16]Key) error {
	if strings.TrimSpace(spec) == "" {
		return nil
	}
	for _, part := range strings.Split(spec, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			return fmt.Errorf("bad keymap entry %q (want name=code)", part)
		}
		key, ok := keyNames[strings.ToLower(kv[0])]
		if !ok {
			return fmt.Errorf("unknown key name %q", kv[0])
		}
		code, err := strconv.ParseUint(kv[1], 10, 16)
		if err != nil {
			return fmt.Errorf("bad key code %q: %w", kv[1], err)
		}
		m[uint16(code)] = key
	}
	return nil
}

func isRepeatable(k Key) bool { return k == KeyUp || k == KeyDown || k == KeyLeft || k == KeyRight }

// -------------------------------------------------------------------- evdev

const (
	evSyn      = 0x00
	evKey      = 0x01
	synDropped = 3
)

// FindKeyboard returns the keyboard the launcher named, or one of its fixed
// paths. It never searches by name or number: in the Gh0st OS sandbox those find
// the real keyboard, which the app cannot open.
func FindKeyboard() (string, error) {
	for _, p := range []string{
		os.Getenv("LV_LINUX_KEYBOARD_DEVICE"),
		os.Getenv("APPLAUNCH_LINUX_KEYBOARD_DEVICE"),
		"/dev/input/cardputer-zero-internal",
		"/dev/input/by-path/platform-3f804000.i2c-event",
	} {
		if p == "" {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("keyboard event device not found; pass its path with -kbd (see docs/SETUP.md)")
}

// Evdev reads raw key events from an evdev device.
type Evdev struct {
	f *os.File
}

func OpenEvdev(path string) (*Evdev, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w (is the user in the 'input' group?)", path, err)
	}
	return &Evdev{f: f}, nil
}

func (r *Evdev) Close() error { return r.f.Close() }

// errDropped means the kernel dropped events, so key releases may be missing.
var errDropped = errors.New("key events dropped")

// Next blocks until a key event arrives and returns its code and value
// (0 release, 1 press, 2 autorepeat), or errDropped, after which it can go on.
func (r *Evdev) Next() (code uint16, value int32, err error) {
	tv := int(unsafe.Sizeof(unix.Timeval{})) // struct input_event starts with a timeval
	buf := make([]byte, tv+8)
	for {
		if _, err = readFull(r.f, buf); err != nil {
			return 0, 0, err
		}
		typ, code := binary.LittleEndian.Uint16(buf[tv:]), binary.LittleEndian.Uint16(buf[tv+2:])
		if typ == evSyn && code == synDropped {
			return 0, 0, errDropped
		}
		if typ != evKey {
			continue
		}
		return code, int32(binary.LittleEndian.Uint32(buf[tv+4:])), nil
	}
}

func readFull(f *os.File, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		m, err := f.Read(b[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// Holding Esc exits the app (store guideline: a long press of Esc exits, a
// short press only goes back). After ExitWarnAfter the app shows a warning;
// if the key is still down at ExitAfter (measured from the press) it quits.
const (
	ExitWarnAfter = 1 * time.Second
	ExitAfter     = 3 * time.Second
)

// holdToQuit turns a Back key into:
//   - KeyBack on release, if released before warn;
//   - KeyExitWarn at warn while still held, then KeyExitCancel if released
//     before quit, or KeyQuit at quit (nothing more on release).
//
// With osHold set (Gh0st OS) the shell acts on a held Esc itself, so a hold does
// nothing here: only the KeyBack of a short press is sent.
//
// It uses timers rather than autorepeat events because not every keyboard
// driver sends them. gen discards a timer from an earlier press that fires
// after its press was already released.
type holdToQuit struct {
	warn, quit time.Duration
	send       func(Key)
	osHold     bool

	mu    sync.Mutex
	timer *time.Timer
	gen   int
	down  bool
	stage int // 0 = short so far, 1 = warning shown, 2 = quit sent
}

func (h *holdToQuit) press() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.down {
		return
	}
	h.down, h.stage = true, 0
	h.gen++
	gen := h.gen
	h.timer = time.AfterFunc(h.warn, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if gen != h.gen || !h.down || h.stage != 0 {
			return
		}
		h.stage = 1
		if h.osHold {
			return
		}
		h.send(KeyExitWarn)
		h.timer = time.AfterFunc(h.quit-h.warn, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if gen != h.gen || !h.down || h.stage != 1 {
				return
			}
			h.stage = 2
			h.send(KeyQuit)
		})
	})
}

func (h *holdToQuit) release() { h.end(true) }

// cancel forgets a held key whose release will never be seen.
func (h *holdToQuit) cancel() { h.end(false) }

func (h *holdToQuit) end(released bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.down {
		return
	}
	h.down = false
	h.gen++
	h.timer.Stop()
	switch {
	case h.stage == 0 && released:
		h.send(KeyBack)
	case h.stage == 1 && !h.osHold:
		h.send(KeyExitCancel)
	}
}

// PumpEvdev turns key events into app keys on out until the device closes.
// Keys mapped to Back are short-press Back, hold-to-quit; with osHold the OS
// handles the hold (see holdToQuit).
func PumpEvdev(r *Evdev, km map[uint16]Key, osHold bool, out chan<- Key) {
	send := func(k Key) {
		select {
		case out <- k:
		default:
		}
	}
	back := &holdToQuit{warn: ExitWarnAfter, quit: ExitAfter, send: send, osHold: osHold}
	defer back.cancel()
	for {
		code, val, err := r.Next()
		if errors.Is(err, errDropped) {
			back.cancel()
			continue
		}
		if err != nil {
			return
		}
		k, ok := km[code]
		if !ok {
			continue
		}
		if k == KeyBack {
			switch val {
			case 1:
				back.press()
			case 0:
				back.release()
			}
			continue
		}
		if val == 1 || (val == 2 && isRepeatable(k)) {
			send(k)
		}
	}
}

// ------------------------------------------------------------------- stdin

// Stdin reads keys from a terminal for development on a laptop or over
// SSH: arrows, Enter, Esc, Backspace, 1-9 and the same letter keys.
type Stdin struct {
	saved *term.State
}

// OpenStdin turns off line buffering and echo so single keys arrive at once.
// It deliberately does not use term.MakeRaw: that would also disable Ctrl-C
// and output newline translation, which matter when running over SSH.
func OpenStdin() *Stdin {
	s := &Stdin{}
	fd := int(os.Stdin.Fd())
	saved, err := term.GetState(fd)
	if err != nil { // not a terminal (piped input): read it as-is
		return s
	}
	s.saved = saved
	if t, err := unix.IoctlGetTermios(fd, unix.TCGETS); err == nil {
		t.Lflag &^= unix.ICANON | unix.ECHO
		t.Cc[unix.VMIN] = 1
		t.Cc[unix.VTIME] = 0
		// Best effort: if this fails, keys still arrive after Enter.
		_ = unix.IoctlSetTermios(fd, unix.TCSETS, t)
	}
	return s
}

func (s *Stdin) Close() {
	if s.saved != nil {
		// Best effort at exit; `reset` fixes the terminal if this ever fails.
		_ = term.Restore(int(os.Stdin.Fd()), s.saved)
	}
}

// stdinDecoder turns terminal bytes into keys. It keeps an unfinished escape
// sequence between reads, because a 3-byte arrow sequence can be split
// across two read() calls when keys repeat quickly.
type stdinDecoder struct {
	pend []byte
}

// feed decodes one read() chunk. A lone Esc that is the whole chunk is
// KeyBack; an Esc (or Esc+'[' prefix) at the end of a longer chunk is held
// until the next read decides whether it starts a sequence.
func (d *stdinDecoder) feed(b []byte) []Key {
	data := append(d.pend, b...)
	d.pend = nil
	var out []Key
	for i := 0; i < len(data); {
		c := data[i]
		if c != 0x1b {
			if k, ok := stdinByteKey(c); ok {
				out = append(out, k)
			}
			i++
			continue
		}
		// c is Esc.
		if i+1 == len(data) {
			if len(data) == 1 { // the whole input is one Esc keypress
				out = append(out, KeyBack)
			} else {
				d.pend = append([]byte(nil), data[i:]...)
			}
			break
		}
		switch data[i+1] {
		case '[', 'O': // CSI or SS3: params 0x20-0x3F, then a final byte 0x40-0x7E
			j := i + 2
			for j < len(data) && data[j] >= 0x20 && data[j] <= 0x3F {
				j++
			}
			if j == len(data) { // incomplete: wait for the rest
				d.pend = append([]byte(nil), data[i:]...)
				return out
			}
			switch data[j] {
			case 'A':
				out = append(out, KeyUp)
			case 'B':
				out = append(out, KeyDown)
			case 'C':
				out = append(out, KeyRight)
			case 'D':
				out = append(out, KeyLeft)
			}
			i = j + 1
		default: // Esc followed by an ordinary key
			out = append(out, KeyBack)
			i++
		}
	}
	return out
}

func stdinByteKey(c byte) (Key, bool) {
	switch {
	case c == 0x1b, c == 0x7f, c == 0x08, c == '`':
		return KeyBack, true
	case c == '\r', c == '\n':
		return KeyEnter, true
	case c >= '1' && c <= '9':
		return KeyDigit1 + Key(c-'1'), true
	case c == 'k', c == ';':
		return KeyUp, true
	case c == 'j', c == '.':
		return KeyDown, true
	case c == 's':
		return KeyScan, true
	case c == 'f':
		return KeyFilter, true
	case c == 'a':
		return KeyActive, true
	case c == 'c':
		return KeyClear, true
	case c == 'b':
		return KeyTest, true
	case c == 'q':
		return KeyQuit, true
	}
	return 0, false
}

// decodeStdin decodes a single chunk with no state carried over.
func decodeStdin(b []byte) []Key {
	var d stdinDecoder
	return d.feed(b)
}

func PumpStdin(out chan<- Key) {
	buf := make([]byte, 64)
	var dec stdinDecoder
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil || n == 0 {
			return
		}
		for _, k := range dec.feed(buf[:n]) {
			select {
			case out <- k:
			default:
			}
		}
	}
}
