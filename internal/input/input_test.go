package input

import (
	"sync"
	"testing"
	"time"
)

func TestKeymap(t *testing.T) {
	m := DefaultKeymap()
	if m[103] != KeyUp || m[2] != KeyDigit1 || m[10].Digit() != 8 {
		t.Error("default keymap wrong")
	}
	if err := ParseKeymap("up=200,back=15", m); err != nil {
		t.Fatal(err)
	}
	if m[200] != KeyUp || m[15] != KeyBack {
		t.Error("override not applied")
	}
	for _, bad := range []string{"up", "nope=1", "up=x"} {
		if ParseKeymap(bad, DefaultKeymap()) == nil {
			t.Errorf("%q should fail", bad)
		}
	}
}

func TestDecodeStdin(t *testing.T) {
	if k := decodeStdin([]byte{0x1b, '[', 'A'}); len(k) != 1 || k[0] != KeyUp {
		t.Errorf("arrow up: %v", k)
	}
	if k := decodeStdin([]byte{0x1b}); len(k) != 1 || k[0] != KeyBack {
		t.Errorf("esc: %v", k)
	}
	if k := decodeStdin([]byte("3\r")); len(k) != 2 || k[0].Digit() != 2 || k[1] != KeyEnter {
		t.Errorf("digit+enter: %v", k)
	}
}

func TestStdinSplitArrow(t *testing.T) {
	var d stdinDecoder
	// Held Down arrow split across reads must never produce KeyBack.
	a := d.feed([]byte("\x1b[B\x1b[B\x1b[B\x1b[B\x1b[B\x1b"))
	b := d.feed([]byte("[B\x1b["))
	c := d.feed([]byte("B"))
	got := append(append(a, b...), c...)
	if len(got) != 7 {
		t.Fatalf("want 7 downs, got %v", got)
	}
	for _, k := range got {
		if k != KeyDown {
			t.Fatalf("want only KeyDown, got %v", got)
		}
	}
	// Modified arrow (Ctrl+Up) and SS3 arrow are arrows, not stray keys.
	if k := decodeStdin([]byte("\x1b[1;5A\x1bOB")); len(k) != 2 || k[0] != KeyUp || k[1] != KeyDown {
		t.Errorf("csi params / ss3: %v", k)
	}
	// Esc held at the end of a chunk, then an ordinary key: Back, then the key.
	var e stdinDecoder
	if k := e.feed([]byte("3\x1b")); len(k) != 1 || k[0].Digit() != 2 {
		t.Errorf("held esc: %v", k)
	}
	if k := e.feed([]byte("q")); len(k) != 2 || k[0] != KeyBack || k[1] != KeyQuit {
		t.Errorf("esc then q: %v", k)
	}
}

func TestHoldToQuit(t *testing.T) {
	var mu sync.Mutex
	var got []Key
	h := &holdToQuit{warn: 40 * time.Millisecond, quit: 120 * time.Millisecond, send: func(k Key) {
		mu.Lock()
		got = append(got, k)
		mu.Unlock()
	}}
	take := func() []Key {
		mu.Lock()
		defer mu.Unlock()
		k := got
		got = nil
		return k
	}
	same := func(a, b []Key) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}

	// Short press: Back on release only.
	h.press()
	h.release()
	time.Sleep(160 * time.Millisecond)
	if k := take(); !same(k, []Key{KeyBack}) {
		t.Fatalf("short press: %v", k)
	}

	// Held past warn, released before quit: warning, then cancel; no Back, no Quit.
	h.press()
	time.Sleep(70 * time.Millisecond)
	if k := take(); !same(k, []Key{KeyExitWarn}) {
		t.Fatalf("warn while held: %v", k)
	}
	h.release()
	time.Sleep(120 * time.Millisecond)
	if k := take(); !same(k, []Key{KeyExitCancel}) {
		t.Fatalf("release after warn: %v", k)
	}

	// Held to the end: warning then Quit while held; nothing on release.
	h.press()
	h.press() // a duplicate press (autorepeat) must not restart the timers
	time.Sleep(180 * time.Millisecond)
	if k := take(); !same(k, []Key{KeyExitWarn, KeyQuit}) {
		t.Fatalf("full hold: %v", k)
	}
	h.release()
	h.release() // stray release does nothing
	if k := take(); len(k) != 0 {
		t.Fatalf("release after quit: %v", k)
	}
}

func TestHoldBelongsToTheOS(t *testing.T) {
	var mu sync.Mutex
	var got []Key
	h := &holdToQuit{warn: 20 * time.Millisecond, quit: 40 * time.Millisecond, osHold: true, send: func(k Key) {
		mu.Lock()
		got = append(got, k)
		mu.Unlock()
	}}
	h.press()
	time.Sleep(80 * time.Millisecond)
	h.release()
	h.press()
	h.cancel() // events dropped or keyboard closed: no Back
	mu.Lock()
	if len(got) != 0 {
		t.Fatalf("a held or lost Esc sent %v", got)
	}
	mu.Unlock()
	h.press()
	h.release()
	if len(got) != 1 || got[0] != KeyBack {
		t.Fatalf("short press: %v", got)
	}
}

func TestFindKeyboardUsesLauncherEnv(t *testing.T) {
	t.Setenv("LV_LINUX_KEYBOARD_DEVICE", "/dev/null")
	if p, err := FindKeyboard(); err != nil || p != "/dev/null" {
		t.Fatal(p, err)
	}
}
