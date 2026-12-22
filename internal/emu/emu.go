// Package emu is a desktop emulator for developing the UI without a
// Cardputer Zero: a local web page shows the screen and sends the browser's
// key presses and releases back as Linux key events.
//
// Server is both a display.Display and an input.EventSource, so the app runs
// through the same key map and hold-Esc-to-exit logic as on the device. It
// uses only the standard library (net/http, server-sent events), so the
// build stays cgo-free.
package emu

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"droidbeacon/internal/gfx"
)

//go:embed page.html
var page []byte

// keyEvent is one browser key event translated to evdev terms.
type keyEvent struct {
	code  uint16
	value int32
}

// Server serves the emulator page, streams frames to it and collects keys.
type Server struct {
	ln   net.Listener
	srv  *http.Server
	done chan struct{}
	once sync.Once

	keys chan keyEvent

	mu    sync.Mutex
	frame string // latest frame as base64 PNG
	prev  []uint16
	subs  map[chan struct{}]struct{}

	enc png.Encoder
	buf bytes.Buffer
}

// Listen starts the emulator's web server on addr (e.g. 127.0.0.1:8320).
func Listen(addr string) (*Server, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("emulator: %w", err)
	}
	s := &Server{
		ln:   ln,
		done: make(chan struct{}),
		keys: make(chan keyEvent, 64),
		subs: map[chan struct{}]struct{}{},
		enc:  png.Encoder{CompressionLevel: png.BestSpeed},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handlePage)
	mux.HandleFunc("GET /events", s.handleEvents)
	mux.HandleFunc("POST /key", s.handleKey)
	s.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = s.srv.Serve(ln) }() // returns ErrServerClosed after Close
	return s, nil
}

// URL is the address to open in a browser.
func (s *Server) URL() string { return "http://" + s.ln.Addr().String() + "/" }

func (s *Server) String() string { return "emulator at " + s.URL() }

// Present encodes the canvas as a PNG and pushes it to every open page.
// Unchanged frames are skipped, as the framebuffer backend skips unchanged rows.
func (s *Server) Present(c *gfx.Canvas) error {
	if slices.Equal(c.Pix, s.prev) {
		return nil
	}
	s.prev = append(s.prev[:0], c.Pix...)
	s.buf.Reset()
	if err := s.enc.Encode(&s.buf, c.Image(1)); err != nil {
		return err
	}
	frame := base64.StdEncoding.EncodeToString(s.buf.Bytes())

	s.mu.Lock()
	s.frame = frame
	for ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default: // that page already has a frame pending; it reads the newest
		}
	}
	s.mu.Unlock()
	return nil
}

// Next blocks until the page sends a key event. It returns io.EOF once the
// server is closed, which ends input.PumpEvents.
func (s *Server) Next() (uint16, int32, error) {
	select {
	case e := <-s.keys:
		return e.code, e.value, nil
	case <-s.done:
		return 0, 0, io.EOF
	}
}

// Close tells open pages the app has exited and stops the server.
func (s *Server) Close() error {
	var err error
	s.once.Do(func() {
		close(s.done)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		err = s.srv.Shutdown(ctx)
		if errors.Is(err, context.DeadlineExceeded) {
			err = s.srv.Close()
		}
	})
	return err
}

func (s *Server) handlePage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(page) // a failed write means the browser went away
}

// handleEvents streams frames as server-sent events: "data:" carries a
// base64 PNG, and a final "bye" event says the app has exited.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")

	notify := make(chan struct{}, 1)
	notify <- struct{}{} // send the current frame straight away
	s.mu.Lock()
	s.subs[notify] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subs, notify)
		s.mu.Unlock()
	}()

	for {
		select {
		case <-notify:
			s.mu.Lock()
			f := s.frame
			s.mu.Unlock()
			if f == "" {
				continue
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", f); err != nil {
				return
			}
			fl.Flush()
		case <-s.done:
			_, _ = io.WriteString(w, "event: bye\ndata: \n\n") // best effort; the page also notices the closed stream
			fl.Flush()
			return
		case <-r.Context().Done():
			return
		}
	}
}

// handleKey takes one key event: code is a KeyboardEvent.code (e.g.
// "ArrowUp") and v is 0 release, 1 press or 2 autorepeat.
func (s *Server) handleKey(w http.ResponseWriter, r *http.Request) {
	code, ok := LinuxKeyCode(r.FormValue("code"))
	v, err := strconv.Atoi(r.FormValue("v"))
	if err != nil || v < 0 || v > 2 {
		http.Error(w, "bad v", http.StatusBadRequest)
		return
	}
	if ok {
		select {
		case s.keys <- keyEvent{code: code, value: int32(v)}:
		case <-s.done:
		case <-r.Context().Done():
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// browserKeys maps KeyboardEvent.code values to Linux KEY_* codes, so the
// device key map (and any -keymap override) applies unchanged.
var browserKeys = map[string]uint16{
	"Escape": 1, "Digit1": 2, "Digit2": 3, "Digit3": 4, "Digit4": 5, "Digit5": 6,
	"Digit6": 7, "Digit7": 8, "Digit8": 9, "Digit9": 10, "Digit0": 11,
	"Minus": 12, "Equal": 13, "Backspace": 14, "Tab": 15,
	"KeyQ": 16, "KeyW": 17, "KeyE": 18, "KeyR": 19, "KeyT": 20, "KeyY": 21,
	"KeyU": 22, "KeyI": 23, "KeyO": 24, "KeyP": 25,
	"BracketLeft": 26, "BracketRight": 27, "Enter": 28,
	"KeyA": 30, "KeyS": 31, "KeyD": 32, "KeyF": 33, "KeyG": 34, "KeyH": 35,
	"KeyJ": 36, "KeyK": 37, "KeyL": 38, "Semicolon": 39, "Quote": 40,
	"Backquote": 41, "Backslash": 43,
	"KeyZ": 44, "KeyX": 45, "KeyC": 46, "KeyV": 47, "KeyB": 48, "KeyN": 49,
	"KeyM": 50, "Comma": 51, "Period": 52, "Slash": 53, "Space": 57,
	"NumpadEnter": 96, "ArrowUp": 103, "ArrowLeft": 105, "ArrowRight": 106, "ArrowDown": 108,
}

// LinuxKeyCode returns the Linux KEY_* code for a KeyboardEvent.code.
func LinuxKeyCode(browserCode string) (uint16, bool) {
	c, ok := browserKeys[browserCode]
	return c, ok
}
