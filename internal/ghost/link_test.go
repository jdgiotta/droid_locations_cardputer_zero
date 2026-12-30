package ghost

import (
	"os"
	"syscall"
	"testing"
	"time"
)

func TestLink(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET|syscall.SOCK_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	shell := os.NewFile(uintptr(fds[1]), "shell")
	defer shell.Close()
	l := newLink(os.NewFile(uintptr(fds[0]), "app"))
	expect := func(want string) {
		t.Helper()
		shell.SetReadDeadline(time.Now().Add(2 * time.Second))
		b := make([]byte, 64)
		n, err := shell.Read(b)
		if string(b[:n]) != want {
			t.Fatalf("got %q %v, want %q", b[:n], err, want)
		}
	}
	shell.Write([]byte("hello\t5\tkeys bar"))
	expect("hello\t5")
	l.Awake(true)
	l.Awake(true) // sent once
	expect("awake\t1")
	shell.Write([]byte("unknown\tverb"))
	shell.Write([]byte("pause"))
	if ev := <-l.Events(); ev != "pause" {
		t.Fatal(ev)
	}
	l.Awake(false)
	expect("awake\t0")
	l.CloseHint()
	expect("close-hint")
	l.Paused()
	expect("paused")
}

func TestNoLink(t *testing.T) {
	t.Setenv("GH0ST_SHELL_FD", "")
	l := Open()
	if l != nil || l.Events() != nil {
		t.Fatal("want no link")
	}
	l.Awake(true)
	l.CloseHint()
	l.Paused()
}
