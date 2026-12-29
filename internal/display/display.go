// Package display shows finished canvases: the Linux framebuffer (the
// Cardputer Zero LCD) and a PNG writer for development.
package display

import (
	"encoding/binary"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"droidbeacon/internal/gfx"
)

// Display shows a finished Canvas.
type Display interface {
	Present(c *gfx.Canvas) error
	// Hide tells the display that another app owns the screen now: nothing may
	// be drawn, not even at Close, until the next Present, which draws it all.
	Hide()
	Close() error
}

// ------------------------------------------------------------- framebuffer

// fbdev ioctls; not defined in golang.org/x/sys/unix.
const (
	fbiogetVscreeninfo = 0x4600
	fbiogetFscreeninfo = 0x4602
)

// ioctlPtr runs an ioctl whose argument is a pointer to a struct that the
// kernel fills in. x/sys/unix has no exported helper for arbitrary structs.
func ioctlPtr(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, fd, req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}

// FB draws to a Linux fbdev device. On the Cardputer Zero the ST7789V
// is exposed by the kernel DRM driver with fbdev emulation (/dev/fb_lcd),
// RGB565, and the panel is natively 170x320 (portrait).
type FB struct {
	f      *os.File
	mem    []byte
	w, h   int // framebuffer size in pixels
	bpp    int
	stride int // bytes per line
	rot    int // 0, 90, 180, 270: how the logical canvas is rotated onto the fb
	rOff, gOff, bOff,
	rLen, gLen, bLen int
	prev   []byte // last frame written, to flush only changed rows
	frame  []byte // scratch buffer for the next frame, reused every Present
	first  bool   // the next Present writes every row
	hidden bool
}

// findFramebuffer returns the screen the launcher named, or the LCD's fixed
// path. It never guesses a numbered device: the numbers change between boots.
func findFramebuffer() string {
	for _, v := range []string{"LV_LINUX_FBDEV_DEVICE", "APPLAUNCH_LINUX_FBDEV_DEVICE"} {
		if p := os.Getenv(v); p != "" {
			return p
		}
	}
	return "/dev/fb_lcd"
}

func OpenFB(path string, rotate int) (*FB, error) {
	if rotate != -1 && rotate != 0 && rotate != 90 && rotate != 180 && rotate != 270 {
		return nil, fmt.Errorf("invalid rotation %d (use 0, 90, 180 or 270)", rotate)
	}
	if path == "" {
		path = findFramebuffer()
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open framebuffer %s: %w (is the user in the 'video' group?)", path, err)
	}
	var v [40]uint32 // struct fb_var_screeninfo (160 bytes)
	if err := ioctlPtr(f.Fd(), fbiogetVscreeninfo, unsafe.Pointer(&v[0])); err != nil {
		_ = f.Close() // cleanup on a path that already failed; the original error is returned
		return nil, fmt.Errorf("FBIOGET_VSCREENINFO: %w", err)
	}
	d := &FB{f: f, first: true,
		w: int(v[0]), h: int(v[1]), bpp: int(v[6]),
		rOff: int(v[8]), rLen: int(v[9]),
		gOff: int(v[11]), gLen: int(v[12]),
		bOff: int(v[14]), bLen: int(v[15]),
	}
	virtW, virtH := int(v[2]), int(v[3])

	var fix [128]byte // struct fb_fix_screeninfo (80 bytes on 64-bit, 68 on 32-bit)
	lineOff := 48
	if unsafe.Sizeof(uintptr(0)) == 4 {
		lineOff = 44
	}
	d.stride = virtW * d.bpp / 8
	if ioctlPtr(f.Fd(), fbiogetFscreeninfo, unsafe.Pointer(&fix[0])) == nil {
		if ll := int(binary.LittleEndian.Uint32(fix[lineOff:])); ll >= d.w*d.bpp/8 {
			d.stride = ll
		}
	}
	if d.bpp != 16 && d.bpp != 32 {
		_ = f.Close() // cleanup on a path that already failed; the original error is returned
		return nil, fmt.Errorf("framebuffer %s is %d bpp; only 16 and 32 are supported", path, d.bpp)
	}
	if virtH < d.h {
		virtH = d.h
	}
	d.mem, err = unix.Mmap(int(f.Fd()), 0, d.stride*virtH, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		_ = f.Close() // cleanup on a path that already failed; the original error is returned
		return nil, fmt.Errorf("mmap framebuffer: %w", err)
	}
	d.prev = make([]byte, d.stride*d.h)

	switch {
	case rotate >= 0:
		d.rot = rotate
	case d.w == gfx.ScreenH && d.h == gfx.ScreenW: // native portrait panel
		d.rot = 90
	default:
		d.rot = 0
	}
	if d.rot%180 == 0 && (d.w < gfx.ScreenW || d.h < gfx.ScreenH) || d.rot%180 == 90 && (d.w < gfx.ScreenH || d.h < gfx.ScreenW) {
		_ = d.Close() // cleanup on a path that already failed; the original error is returned
		return nil, fmt.Errorf("framebuffer is %dx%d, too small for the %dx%d UI at rotation %d", d.w, d.h, gfx.ScreenW, gfx.ScreenH, d.rot)
	}
	return d, nil
}

func (d *FB) String() string {
	return fmt.Sprintf("%s %dx%d %dbpp rot=%d", d.f.Name(), d.w, d.h, d.bpp, d.rot)
}

// pixel packs an RGB565 value into the framebuffer's native format.
// native565 reports whether the framebuffer is RGB565 laid out exactly like
// the canvas, so pixels can be copied without conversion.
func (d *FB) native565() bool {
	return d.bpp == 16 && d.rLen == 5 && d.gLen == 6 && d.bLen == 5 && d.rOff == 11 && d.gOff == 5 && d.bOff == 0
}

func (d *FB) pixel(p uint16) uint32 {
	r, g, b := uint32(p>>11&31), uint32(p>>5&63), uint32(p&31)
	if d.native565() {
		return uint32(p)
	}
	r8, g8, b8 := r<<3|r>>2, g<<2|g>>4, b<<3|b>>2
	return r8>>(8-uint(d.rLen))<<uint(d.rOff) | g8>>(8-uint(d.gLen))<<uint(d.gOff) | b8>>(8-uint(d.bLen))<<uint(d.bOff)
}

// dst maps a logical canvas pixel to framebuffer coordinates.
func (d *FB) dst(cx, cy int) (int, int) {
	switch d.rot {
	case 90:
		return gfx.ScreenH - 1 - cy, cx
	case 180:
		return gfx.ScreenW - 1 - cx, gfx.ScreenH - 1 - cy
	case 270:
		return cy, gfx.ScreenW - 1 - cx
	}
	return cx, cy
}

func (d *FB) Present(c *gfx.Canvas) error {
	bytesPP := d.bpp / 8
	if len(d.frame) != d.stride*d.h {
		d.frame = make([]byte, d.stride*d.h)
	}
	frame := d.frame
	cw, ch := c.W, c.H
	if d.rot == 0 && d.native565() {
		// Common case: same layout as the canvas, so copy each row directly.
		for cy := 0; cy < ch && cy < d.h; cy++ {
			row := frame[cy*d.stride:]
			for cx, p := range c.Pix[cy*cw : cy*cw+min(cw, d.w)] {
				row[2*cx], row[2*cx+1] = byte(p), byte(p>>8)
			}
		}
	} else {
		native := d.native565()
		for cy := range ch {
			for cx := range cw {
				x, y := d.dst(cx, cy)
				p := c.Pix[cy*cw+cx]
				v := uint32(p)
				if !native {
					v = d.pixel(p)
				}
				o := y*d.stride + x*bytesPP
				if bytesPP == 2 {
					frame[o], frame[o+1] = byte(v), byte(v>>8)
				} else {
					frame[o], frame[o+1], frame[o+2], frame[o+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
				}
			}
		}
	}
	// Only touch rows that changed: on this panel every write is an SPI
	// flush. The first frame writes everything.
	for y := 0; y < d.h; y++ {
		row := frame[y*d.stride : (y+1)*d.stride]
		if !d.first && string(row) == string(d.prev[y*d.stride:(y+1)*d.stride]) {
			continue
		}
		copy(d.mem[y*d.stride:], row)
		copy(d.prev[y*d.stride:], row)
	}
	d.first, d.hidden = false, false
	return nil
}

func (d *FB) Hide() { d.first, d.hidden = true, true }

func (d *FB) Close() error {
	if d.mem != nil {
		if !d.hidden {
			clear(d.mem) // leave a black screen for the launcher
		}
		_ = unix.Munmap(d.mem) // only fails on a bad mapping; the fd close below still runs
		d.mem = nil
	}
	return d.f.Close()
}

// --------------------------------------------------------------------- PNG

// PNG writes the latest frame to <dir>/latest.png (throttled), which
// is handy for developing the UI on a laptop or over SSH.
type PNG struct {
	dir   string
	scale int
	last  time.Time
}

func NewPNG(dir string, scale int) (*PNG, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &PNG{dir: dir, scale: scale}, nil
}

func (p *PNG) Present(c *gfx.Canvas) error {
	if time.Since(p.last) < 250*time.Millisecond {
		return nil
	}
	p.last = time.Now()
	return SavePNG(filepath.Join(p.dir, "latest.png"), c, p.scale)
}

func (p *PNG) Hide() {}

func (p *PNG) Close() error { return nil }

func SavePNG(path string, c *gfx.Canvas, scale int) error {
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := png.Encode(f, c.Image(scale)); err != nil {
		_ = f.Close() // cleanup on a path that already failed; the original error is returned
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
