// droid-beacon-helper broadcasts a beacon for the Droid Beacon app. systemd
// starts it from droid-beacon-helper.socket as an unprivileged dynamic user
// that holds only the two Bluetooth capabilities. See internal/helper.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"droidbeacon/internal/helper"
	"droidbeacon/internal/radio"
)

func main() {
	dev := flag.Int("hci", 0, "Bluetooth controller number (hciN)")
	cleanup := flag.Bool("cleanup", false, "ExecStopPost: stop advertising if the helper crashed")
	flag.Parse()

	if *cleanup {
		// After a clean exit there is nothing to do, and switching
		// advertising off could disturb another program.
		if os.Getenv("SERVICE_RESULT") == "success" {
			return
		}
		if r, err := radio.NewHCI(*dev, false); err == nil {
			_ = r.ForceStopAdvertising()
			r.Close()
		}
		return
	}

	l, err := helper.Listener()
	if err != nil {
		fmt.Fprintln(os.Stderr, "droid-beacon-helper:", err)
		os.Exit(1)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	go func() { <-sig; l.Close() }()

	s := &helper.Server{
		Open:  func() (radio.Radio, error) { return radio.NewHCI(*dev, false) },
		Lease: 4 * time.Second,
		Idle:  30 * time.Second,
	}
	if err := s.Serve(l); err != nil {
		fmt.Fprintln(os.Stderr, "droid-beacon-helper:", err)
		os.Exit(1)
	}
}
