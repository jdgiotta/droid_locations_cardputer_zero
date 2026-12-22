//go:build noemu

package main

import (
	"errors"

	"droidbeacon/internal/display"
	"droidbeacon/internal/input"
)

func openEmulator(string) (display.Display, input.EventSource, error) {
	return nil, nil, errors.New("-display web: this build has no emulator (built with -tags noemu)")
}
