// Package ghost speaks the optional Gh0st OS shell link: it lets the app keep
// the screen on while broadcasting and pause cleanly. On stock firmware there
// is no link, and every method on the nil *Link does nothing.
package ghost

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

type Link struct {
	f     *os.File
	msgs  chan string
	awake bool
}

// Open returns the link the shell passed in GH0ST_SHELL_FD, or nil.
func Open() *Link {
	fd, err := strconv.Atoi(os.Getenv("GH0ST_SHELL_FD"))
	if err != nil || fd < 3 {
		return nil
	}
	syscall.CloseOnExec(fd)
	if syscall.SetNonblock(fd, true) != nil {
		return nil
	}
	return newLink(os.NewFile(uintptr(fd), "gh0st-link"))
}

func newLink(f *os.File) *Link {
	l := &Link{f: f, msgs: make(chan string, 16)}
	go l.read()
	return l
}

func (l *Link) read() {
	buf := make([]byte, 8192)
	for {
		n, err := l.f.Read(buf)
		if err != nil || n == 0 {
			return
		}
		switch verb, _, _ := strings.Cut(string(buf[:n]), "\t"); verb {
		case "hello":
			l.send("hello\t5")
		case "pause", "resume":
			l.msgs <- verb
		}
	}
}

func (l *Link) send(s string) {
	if l != nil {
		_, _ = l.f.Write([]byte(s)) // if it fails, keep running
	}
}

// Events delivers "pause" and "resume". It is nil (never ready) without a link.
func (l *Link) Events() <-chan string {
	if l == nil {
		return nil
	}
	return l.msgs
}

// CloseHint has the shell show "Hold Esc to close", for Esc on the first page.
func (l *Link) CloseHint() { l.send("close-hint") }

// Paused answers "pause". The shell stops the process soon after.
func (l *Link) Paused() { l.send("paused") }

// Awake keeps the screen on while the app is in front, or lets it go dark.
func (l *Link) Awake(on bool) {
	if l == nil || l.awake == on {
		return
	}
	l.awake = on
	if on {
		l.send("awake\t1")
	} else {
		l.send("awake\t0")
	}
}
