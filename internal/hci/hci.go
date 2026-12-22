// Package hci is a minimal raw-HCI client for Linux (AF_BLUETOOTH sockets),
// written against the standard library only.
package hci

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// It speaks just enough of the Bluetooth
// HCI protocol to run a non-connectable advertiser and a LE scanner.

const (
	afBluetooth     = 31
	btprotoHCI      = 1
	hciChanRaw      = 0
	hciChanUser     = 1
	solHCI          = 0
	hciFilterOpt    = 2
	hciDevUpIoctl   = 0x400448C9 // HCIDEVUP = _IOW('H', 201, int)
	hciDevDownIoctl = 0x400448CA // HCIDEVDOWN = _IOW('H', 202, int)

	pktCommand = 0x01
	pktEvent   = 0x04

	evCmdComplete  = 0x0E
	evCmdStatus    = 0x0F
	evLEMeta       = 0x3E
	subLEAdvReport = 0x02
)

func opcode(ogf, ocf uint16) uint16 { return ogf<<10 | ocf }

var (
	OpReset           = opcode(0x03, 0x0003)
	OpSetEventMask    = opcode(0x03, 0x0001)
	OpLESetEventMask  = opcode(0x08, 0x0001)
	OpLESetRandomAddr = opcode(0x08, 0x0005)
	OpLESetAdvParams  = opcode(0x08, 0x0006)
	OpLESetAdvData    = opcode(0x08, 0x0008)
	OpLESetAdvEnable  = opcode(0x08, 0x000A)
	OpLESetScanParams = opcode(0x08, 0x000B)
	OpLESetScanEnable = opcode(0x08, 0x000C)
)

// Error is a non-zero status returned by the controller.
type Error struct {
	Op     uint16
	Status byte
}

func (e *Error) Error() string {
	return fmt.Sprintf("HCI command 0x%04X failed: status 0x%02X (%s)", e.Op, e.Status, hciStatusText(e.Status))
}

func hciStatusText(s byte) string {
	switch s {
	case 0x01:
		return "unknown command"
	case 0x0C:
		return "command disallowed"
	case 0x11:
		return "unsupported feature or parameter"
	case 0x12:
		return "invalid parameters"
	case 0x0D, 0x0E, 0x0F:
		return "rejected, limited resources"
	}
	return "see Bluetooth Core spec, Vol 1 Part F"
}

// AdvReport is one received LE advertising report.
type AdvReport struct {
	Time      time.Time
	EventType byte
	AddrType  byte
	Addr      [6]byte // as received (little-endian: Addr[5] is the first octet)
	RSSI      int8
	Data      []byte
}

type hciResp struct {
	op       uint16
	status   byte
	IsStatus bool
	ret      []byte
}

// Conn is an open HCI socket bound to one controller.
type Conn struct {
	f    *os.File
	user bool

	mu   sync.Mutex // serializes commands
	resp chan hciResp
	done chan struct{} // closed when the reader goroutine exits

	cbMu  sync.RWMutex
	onAdv func(AdvReport)
}

// Open opens controller hciN. With user=true it powers the controller down
// and binds HCI_CHANNEL_USER, which gives this process exclusive control: the
// kernel and bluetoothd send no commands while the socket is open, so every
// Command Complete we read is ours. Closing the socket hands the controller
// back (bluetoothd powers it up again). Otherwise, it uses the shared raw
// channel, where completions for other senders' commands are also delivered.
// Both need CAP_NET_RAW and CAP_NET_ADMIN.
func Open(dev int, user bool) (*Conn, error) {
	fd, err := syscall.Socket(afBluetooth, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, btprotoHCI)
	if err != nil {
		return nil, fmt.Errorf("open HCI socket: %w (needs CAP_NET_RAW, see docs/SETUP.md)", err)
	}
	if !user {
		// Bring the controller up if it is down; EALREADY/EBUSY are fine.
		_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), hciDevUpIoctl, uintptr(dev))
	}
	type sockaddrHCI struct{ Family, Dev, Channel uint16 }
	ch := uint16(hciChanRaw)
	if user {
		ch = hciChanUser
	}
	sa := sockaddrHCI{afBluetooth, uint16(dev), ch}
	bind := func() syscall.Errno {
		_, _, e := syscall.Syscall(syscall.SYS_BIND, uintptr(fd), uintptr(unsafe.Pointer(&sa)), unsafe.Sizeof(sa))
		return e
	}
	var e syscall.Errno
	if user {
		// The user channel only binds to a controller that is down. bluetoothd
		// can power it back up between our ioctl and bind, so retry briefly.
		for range 5 {
			_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), hciDevDownIoctl, uintptr(dev))
			if e = bind(); !errors.Is(e, syscall.EBUSY) && !errors.Is(e, syscall.EALREADY) {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
	} else {
		e = bind()
	}
	if e != 0 {
		_ = syscall.Close(fd) // cleanup on a path that already failed; the original error is returned
		hint := "is hci" + fmt.Sprint(dev) + " present? (hciconfig / bluetoothctl list)"
		if user {
			hint = "could not take the controller for exclusive use; is another program using it?"
		}
		return nil, fmt.Errorf("bind hci%d: %w (%s)", dev, e, hint)
	}
	if !user {
		// struct hci_ufilter { u32 type_mask; u32 event_mask[2]; u16 opcode; }
		var flt [16]byte // full struct size incl. padding; some kernels reject a shorter length
		binary.LittleEndian.PutUint32(flt[0:], 1<<pktEvent)
		binary.LittleEndian.PutUint32(flt[4:], 1<<evCmdComplete|1<<evCmdStatus)
		binary.LittleEndian.PutUint32(flt[8:], 1<<(evLEMeta-32))
		if _, _, e := syscall.Syscall6(syscall.SYS_SETSOCKOPT, uintptr(fd), solHCI, hciFilterOpt,
			uintptr(unsafe.Pointer(&flt[0])), uintptr(len(flt)), 0); e != 0 {
			_ = syscall.Close(fd) // cleanup on a path that already failed; the original error is returned
			return nil, fmt.Errorf("set HCI filter: %w", e)
		}
	}
	if err := syscall.SetNonblock(fd, true); err != nil {
		_ = syscall.Close(fd) // cleanup on a path that already failed; the original error is returned
		return nil, err
	}
	h := &Conn{f: os.NewFile(uintptr(fd), "hci"), user: user, resp: make(chan hciResp, 16), done: make(chan struct{})}
	go h.readLoop()
	if user {
		if err := h.initUser(); err != nil {
			_ = h.Close() // cleanup on a path that already failed; the original error is returned
			return nil, err
		}
	}
	return h, nil
}

// initUser resets the controller and enables the events we rely on; with the
// user channel nothing else has done that for us.
func (h *Conn) initUser() error {
	if _, err := h.Cmd(OpReset, nil); err != nil {
		return err
	}
	if _, err := h.Cmd(OpSetEventMask, []byte{0xFF, 0xFF, 0xFB, 0xFF, 0x07, 0xF8, 0xBF, 0x3D}); err != nil {
		return err
	}
	_, err := h.Cmd(OpLESetEventMask, []byte{0xFF, 0x1F, 0, 0, 0, 0, 0, 0})
	return err
}

func (h *Conn) Close() error { return h.f.Close() }

// SetAdvHandler installs the callback for received advertising reports. It is
// called on the reader goroutine and must not block.
func (h *Conn) SetAdvHandler(f func(AdvReport)) {
	h.cbMu.Lock()
	h.onAdv = f
	h.cbMu.Unlock()
}

func (h *Conn) readLoop() {
	defer close(h.done)
	buf := make([]byte, 1024)
	for {
		n, err := h.f.Read(buf)
		if err != nil {
			return
		}
		h.handle(buf[:n], time.Now())
	}
}

func (h *Conn) handle(p []byte, now time.Time) {
	if len(p) < 3 || p[0] != pktEvent {
		return
	}
	evt, plen := p[1], int(p[2])
	if len(p) < 3+plen {
		return
	}
	params := p[3 : 3+plen]
	switch evt {
	case evCmdComplete:
		if len(params) >= 4 {
			h.deliver(hciResp{op: binary.LittleEndian.Uint16(params[1:]), status: params[3], ret: append([]byte(nil), params[4:]...)})
		}
	case evCmdStatus:
		if len(params) >= 4 {
			h.deliver(hciResp{op: binary.LittleEndian.Uint16(params[2:]), status: params[0], IsStatus: true})
		}
	case evLEMeta:
		if len(params) > 0 && params[0] == subLEAdvReport {
			h.cbMu.RLock()
			cb := h.onAdv
			h.cbMu.RUnlock()
			if cb != nil {
				for _, r := range parseAdvReports(params[1:], now) {
					cb(r)
				}
			}
		}
	}
}

func (h *Conn) deliver(r hciResp) {
	select {
	case h.resp <- r:
	default: // nobody is waiting; drop
	}
}

// parseAdvReports decodes the body of an LE Advertising Report meta event
// (everything after the subevent byte): num_reports, then that many
// {event_type, addr_type, addr[6], data_len, data[], rssi} records.
func parseAdvReports(p []byte, now time.Time) []AdvReport {
	if len(p) < 1 {
		return nil
	}
	n := int(p[0])
	p = p[1:]
	var out []AdvReport
	for range n {
		if len(p) < 9 {
			break
		}
		dl := int(p[8])
		if len(p) < 9+dl+1 {
			break
		}
		r := AdvReport{Time: now, EventType: p[0], AddrType: p[1], RSSI: int8(p[9+dl])}
		copy(r.Addr[:], p[2:8])
		r.Data = append([]byte(nil), p[9:9+dl]...)
		out = append(out, r)
		p = p[9+dl+1:]
	}
	return out
}

// Cmd sends an HCI command and waits for its Command Complete (or a failing
// Command Status). It returns the return parameters after the status byte.
func (h *Conn) Cmd(op uint16, params []byte) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for len(h.resp) > 0 { // drop stale responses
		<-h.resp
	}
	select {
	case <-h.done:
		return nil, errors.New("HCI socket closed (controller gone?)")
	default:
	}
	pkt := make([]byte, 0, 4+len(params))
	pkt = append(pkt, pktCommand, byte(op), byte(op>>8), byte(len(params)))
	pkt = append(pkt, params...)
	if _, err := h.f.Write(pkt); err != nil {
		return nil, fmt.Errorf("write HCI command 0x%04X: %w", op, err)
	}
	timeout := time.NewTimer(2 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case r := <-h.resp:
			if r.op != op {
				continue
			}
			if r.status != 0 {
				return nil, &Error{Op: op, Status: r.status}
			}
			if r.IsStatus {
				continue // accepted; Command Complete will follow
			}
			return r.ret, nil
		case <-h.done:
			return nil, errors.New("HCI socket closed (controller gone?)")
		case <-timeout.C:
			return nil, fmt.Errorf("HCI command 0x%04X timed out", op)
		}
	}
}

// IsStatus reports whether err is an Error with the given status.
func IsStatus(err error, status byte) bool {
	var he *Error
	return errors.As(err, &he) && he.Status == status
}
