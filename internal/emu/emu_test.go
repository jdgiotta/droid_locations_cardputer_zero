package emu

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"droidbeacon/internal/gfx"
	"droidbeacon/internal/input"
)

// The browser key codes must land on the same app keys as the device
// keyboard, through the device's own key map.
func TestBrowserKeysMatchDeviceKeymap(t *testing.T) {
	km := input.DefaultKeymap()
	for code, want := range map[string]input.Key{
		"ArrowUp": input.KeyUp, "ArrowDown": input.KeyDown,
		"ArrowLeft": input.KeyLeft, "ArrowRight": input.KeyRight,
		"Semicolon": input.KeyUp, "Period": input.KeyDown,
		"Enter": input.KeyEnter, "NumpadEnter": input.KeyEnter,
		"Escape": input.KeyBack, "Backspace": input.KeyBack, "Backquote": input.KeyBack,
		"KeyQ": input.KeyQuit, "KeyS": input.KeyScan, "KeyF": input.KeyFilter,
		"KeyA": input.KeyActive, "KeyC": input.KeyClear, "KeyB": input.KeyTest,
		"Digit1": input.KeyDigit1, "Digit9": input.KeyDigit1 + 8,
	} {
		lc, ok := LinuxKeyCode(code)
		if !ok || km[lc] != want {
			t.Errorf("%s: linux %d -> %v, want %v", code, lc, km[lc], want)
		}
	}
}

func TestServer(t *testing.T) {
	s, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// The page is served.
	resp, err := http.Get(s.URL())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !bytes.Contains(body, []byte("EventSource")) {
		t.Fatal("page not served")
	}

	// A presented frame reaches the event stream as a decodable PNG.
	c := gfx.NewCanvas(gfx.ScreenW, gfx.ScreenH)
	c.Clear(gfx.Cyan)
	if err := s.Present(c); err != nil {
		t.Fatal(err)
	}
	ev, err := http.Get(s.URL() + "events")
	if err != nil {
		t.Fatal(err)
	}
	defer ev.Body.Close()
	lines := bufio.NewReader(ev.Body)
	line, err := lines.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "data: ") {
		t.Fatalf("event: %q %v", line, err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(strings.TrimPrefix(line, "data: ")))
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != gfx.ScreenW || b.Dy() != gfx.ScreenH {
		t.Fatalf("frame is %v", b)
	}

	// Key events arrive in order with their values; unknown codes are dropped.
	post := func(code, v string) int {
		r, err := http.PostForm(s.URL()+"key", url.Values{"code": {code}, "v": {v}})
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	if st := post("Escape", "1"); st != http.StatusNoContent {
		t.Fatalf("status %d", st)
	}
	post("NoSuchKey", "1")
	post("Escape", "0")
	if st := post("Escape", "7"); st != http.StatusBadRequest {
		t.Fatalf("bad value accepted: %d", st)
	}
	for _, want := range []int32{1, 0} {
		code, v, err := s.Next()
		if err != nil || code != 1 || v != want {
			t.Fatalf("Next = %d %d %v, want 1 %d", code, v, err, want)
		}
	}

	// Close says goodbye to the page and ends Next.
	done := make(chan error, 1)
	go func() { _, _, err := s.Next(); done <- err }()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != io.EOF {
			t.Fatalf("Next after Close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Next did not return after Close")
	}
	rest, _ := io.ReadAll(lines)
	if !bytes.Contains(rest, []byte("event: bye")) {
		t.Fatalf("no bye event, got %q", rest)
	}
}
