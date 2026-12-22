//go:build !noemu

package main

import (
	"fmt"
	"os"

	"droidbeacon/internal/display"
	"droidbeacon/internal/emu"
	"droidbeacon/internal/input"
)

// openEmulator starts the desktop emulator for -display web. The device build
// leaves it out (-tags noemu, see the Makefile): net/http more than doubles
// the binary.
func openEmulator(addr string) (display.Display, input.EventSource, error) {
	s, err := emu.Listen(addr)
	if err != nil {
		return nil, nil, err
	}
	fmt.Fprintln(os.Stderr, "droid-beacon: emulator running, open", s.URL())
	return s, s, nil
}
