// Package helper splits the privileged Bluetooth work out of the app.
//
// The app runs as the user, inside a sandbox on Gh0st OS, and cannot open a
// raw HCI socket there. A small systemd service can: systemd starts it when
// the app connects to its socket, and it exits when idle.
//
// Any program of the user can reach the socket, so the protocol only offers a
// fixed list: start one of the beacons in the table, stop, ping. One message
// per SOCK_SEQPACKET packet:
//
//	start <n>   broadcast beacon.Beacons[n]     -> ok | busy | error\t<text>
//	stop        stop broadcasting               -> ok
//	ping        keep the broadcast alive        -> ok | off
//
// A broadcast lives only as long as its client: it stops when the connection
// closes (the app quit or was killed) and when no message arrives for Lease
// (the app was frozen in the background).
package helper

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"droidbeacon/internal/beacon"
	"droidbeacon/internal/radio"
)

const (
	SocketPath = "/run/droid-beacon/helper.sock"
	maxClients = 8
)

// Server runs the helper's side of the protocol.
type Server struct {
	// Open opens the radio. It is called for each broadcast and closed after
	// it, so nothing holds the controller in between.
	Open  func() (radio.Radio, error)
	Lease time.Duration // a client silent for this long is dropped
	Idle  time.Duration // Serve returns after this long with no client

	mu    sync.Mutex
	owner net.Conn // the client whose beacon is on the air, or nil
	rd    radio.Radio
	stuck error // a beacon may still be on the air and nobody is left to retry

	clients sync.WaitGroup
	nmu     sync.Mutex
	n       int
	conns   map[net.Conn]bool
}

// Serve accepts clients until it has been idle for s.Idle or l is closed.
// It returns an error if a beacon could not be stopped after its client left:
// the caller must then exit with a failure, so systemd runs the cleanup step.
func (s *Server) Serve(l *net.UnixListener) (err error) {
	s.conns = map[net.Conn]bool{}
	defer func() {
		s.nmu.Lock()
		for c := range s.conns {
			c.Close()
		}
		s.nmu.Unlock()
		s.clients.Wait()
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.stuck != nil {
			err = s.stuck
		}
	}()
	for {
		_ = l.SetDeadline(time.Now().Add(s.Idle))
		c, err := l.AcceptUnix()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				if s.count() == 0 {
					return nil
				}
				continue
			}
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		if !allowed(c) || s.count() >= maxClients {
			c.Close()
			continue
		}
		s.nmu.Lock()
		s.n++
		s.conns[c] = true
		s.nmu.Unlock()
		s.clients.Add(1)
		go s.serve(l, c)
	}
}

func (s *Server) count() int {
	s.nmu.Lock()
	defer s.nmu.Unlock()
	return s.n
}

// allowed accepts people (and root), not system services or dynamic users.
func allowed(c *net.UnixConn) bool {
	rc, err := c.SyscallConn()
	if err != nil {
		return false
	}
	ok := false
	_ = rc.Control(func(fd uintptr) {
		cr, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		ok = err == nil && (cr.Uid == 0 || cr.Uid >= 1000 && cr.Uid < 60000)
	})
	return ok
}

func (s *Server) serve(l net.Listener, c net.Conn) {
	defer func() {
		if s.leave(c) != nil {
			l.Close() // ends Serve
		}
		c.Close()
		s.nmu.Lock()
		s.n--
		delete(s.conns, c)
		s.nmu.Unlock()
		s.clients.Done()
	}()
	buf := make([]byte, 64)
	for {
		_ = c.SetDeadline(time.Now().Add(s.Lease))
		n, err := c.Read(buf)
		if err != nil || n == 0 {
			return
		}
		reply := s.handle(c, string(buf[:n]))
		// The work may have taken longer than the lease; that is not the client's fault.
		_ = c.SetDeadline(time.Now().Add(s.Lease))
		if _, err := c.Write([]byte(reply)); err != nil {
			return
		}
	}
}

func (s *Server) handle(c net.Conn, msg string) string {
	verb, arg, _ := strings.Cut(msg, " ")
	switch {
	case verb == "start":
		n, err := strconv.Atoi(arg)
		if err != nil || n < 0 || n >= len(beacon.Beacons) {
			return "error\tunknown beacon"
		}
		return s.start(c, n)
	case msg == "stop":
		if err := s.stop(c); err != nil {
			return "error\t" + short(err) // still c's broadcast: it can try again
		}
		return "ok"
	case msg == "ping":
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.owner == c {
			return "ok"
		}
		return "off"
	}
	return "error\tunknown command"
}

func (s *Server) start(c net.Conn, n int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.owner != nil && s.owner != c {
		return "busy"
	}
	if s.stuck != nil {
		return "error\t" + short(s.stuck)
	}
	if err := s.stopLocked(); err != nil {
		return "error\t" + short(err)
	}
	rd, err := s.Open()
	if err != nil {
		return "error\t" + short(err)
	}
	if err := rd.StartAdvertising(beacon.Beacons[n].Adv); err != nil {
		// It may be on the air all the same. If it cannot be stopped, c owns it.
		s.owner, s.rd = c, rd
		_ = s.stopLocked()
		return "error\t" + short(err)
	}
	s.owner, s.rd = c, rd
	return "ok"
}

// stop ends c's broadcast, if it has one.
func (s *Server) stop(c net.Conn) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.owner != c {
		return nil
	}
	return s.stopLocked()
}

// stopLocked ends the broadcast. If the controller refuses, the beacon may
// still be on the air, so the owner and the radio stay for another try.
func (s *Server) stopLocked() error {
	if s.rd != nil {
		if err := s.rd.StopAdvertising(); err != nil {
			return err
		}
		s.rd.Close()
	}
	s.owner, s.rd = nil, nil
	return nil
}

// leave ends c's broadcast when c is gone. Nobody can retry after that, so a
// failure is kept in s.stuck and ends the helper.
func (s *Server) leave(c net.Conn) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.owner != c {
		return nil
	}
	if err := s.stopLocked(); err != nil {
		s.stuck = fmt.Errorf("could not stop the broadcast: %w", err)
		s.rd.Close() // tries once more
		s.owner, s.rd = nil, nil
	}
	return s.stuck
}

func short(err error) string {
	t := strings.Map(func(r rune) rune {
		if r < 0x20 {
			return ' '
		}
		return r
	}, err.Error())
	if len(t) > 160 {
		t = t[:160]
	}
	return t
}

// Listener returns the socket systemd passed in (socket activation).
func Listener() (*net.UnixListener, error) {
	if os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) || os.Getenv("LISTEN_FDS") != "1" {
		return nil, errors.New("not started by systemd: connect to " + SocketPath + " instead")
	}
	syscall.CloseOnExec(3)
	f := os.NewFile(3, "helper.sock")
	defer f.Close()
	l, err := net.FileListener(f)
	if err != nil {
		return nil, err
	}
	u, ok := l.(*net.UnixListener)
	if !ok {
		return nil, fmt.Errorf("unexpected socket type %T", l)
	}
	return u, nil
}
