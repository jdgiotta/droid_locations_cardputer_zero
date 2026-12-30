package helper

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"droidbeacon/internal/beacon"
	"droidbeacon/internal/radio"
)

const (
	startTimeout = 8 * time.Second // the helper starts on demand and may bring the adapter up
	pingTimeout  = 1 * time.Second
	stopTimeout  = 3 * time.Second // longer than the helper waits for the controller
	busyRetry    = 1 * time.Second
)

// Client is a radio.Radio that asks the helper to broadcast. It is connected
// only while a beacon is on the air, so the helper can exit when it is not.
type Client struct {
	Path string
	c    net.Conn
}

var _ radio.Radio = (*Client)(nil)

func (r *Client) Name() string { return "helper" }

func (r *Client) ask(msg string, d time.Duration) (string, error) {
	_ = r.c.SetDeadline(time.Now().Add(d))
	if _, err := r.c.Write([]byte(msg)); err != nil {
		return "", err
	}
	buf := make([]byte, 256)
	n, err := r.c.Read(buf)
	return string(buf[:n]), err
}

func (r *Client) StartAdvertising(adv []byte) error {
	id := -1
	for i, b := range beacon.Beacons {
		if bytes.Equal(b.Adv, adv) {
			id = i
		}
	}
	if id < 0 {
		return errors.New("the helper only sends beacons from the table")
	}
	if err := r.StopAdvertising(); err != nil {
		return err
	}
	c, err := net.Dial("unixpacket", r.Path)
	if err != nil {
		return errors.New("Bluetooth helper not running (reinstall the app)")
	}
	r.c = c
	giveUp := time.Now().Add(busyRetry)
	for {
		reply, err := r.ask(fmt.Sprintf("start %d", id), startTimeout)
		if err == nil && reply == "ok" {
			return nil
		}
		if err == nil && reply == "busy" && time.Now().Before(giveUp) {
			time.Sleep(50 * time.Millisecond) // our previous broadcast may still be closing
			continue
		}
		r.drop()
		switch {
		case err != nil:
			return errors.New("Bluetooth helper did not answer")
		case reply == "busy":
			return errors.New("another app is broadcasting")
		}
		return errors.New(strings.TrimPrefix(reply, "error\t"))
	}
}

// StopAdvertising ends the broadcast. If the helper reports that the controller
// refused, the connection stays open so the caller can try again.
func (r *Client) StopAdvertising() error {
	if r.c == nil {
		return nil
	}
	reply, err := r.ask("stop", stopTimeout)
	if err == nil && reply != "ok" {
		return errors.New(strings.TrimPrefix(reply, "error\t"))
	}
	r.drop()
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return errors.New("Bluetooth helper did not answer")
	}
	return nil // on any other error the helper is gone, and systemd cleans up after it
}

// Abandon ends the broadcast without waiting: the helper stops it when the
// connection closes, and sees to it that it really ends.
func (r *Client) Abandon() {
	if r.c != nil {
		r.drop()
	}
}

func (r *Client) drop() {
	r.c.Close()
	r.c = nil
}

// KeepAlive tells the helper the app is still running. An error means the
// broadcast has ended.
func (r *Client) KeepAlive() error {
	if r.c == nil {
		return errors.New("not broadcasting")
	}
	if reply, err := r.ask("ping", pingTimeout); err != nil || reply != "ok" {
		r.drop()
		return errors.New("the helper stopped the broadcast")
	}
	return nil
}

func (r *Client) StartScan(bool, func(radio.AdvReport)) error {
	return errors.New("scanner needs -radio hci (see docs/SETUP.md)")
}
func (r *Client) StopScan() error { return nil }
func (r *Client) Close() error    { r.Abandon(); return nil }
