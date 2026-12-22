// Package gfx is a tiny RGB565 drawing layer: canvas, 5x7 text and palette.
package gfx

import (
	"image"
	"math"
)

// Logical screen size. The Cardputer Zero's ST7789V panel is 320x170 when
// held landscape; the framebuffer backend rotates to match whatever the
// kernel exposes.
const (
	ScreenW = 320
	ScreenH = 170
)

// RGB565 helpers and the palette used by the UI.
func RGB(r, g, b uint8) uint16 {
	return uint16(r>>3)<<11 | uint16(g>>2)<<5 | uint16(b>>3)
}

var (
	Black  = RGB(0, 0, 0)
	White  = RGB(255, 255, 255)
	Gray   = RGB(140, 148, 160)
	Dim    = RGB(60, 66, 78)
	Cyan   = RGB(0, 220, 255)
	Amber  = RGB(255, 176, 0)
	Green  = RGB(60, 235, 110)
	Red    = RGB(255, 80, 70)
	Header = RGB(0, 40, 70)
	Sel    = RGB(0, 70, 105)
	Bg     = RGB(4, 8, 16)
)

// Canvas is an RGB565 back buffer.
type Canvas struct {
	W, H int
	Pix  []uint16
}

func NewCanvas(w, h int) *Canvas { return &Canvas{W: w, H: h, Pix: make([]uint16, w*h)} }

func (c *Canvas) Clear(col uint16) {
	for i := range c.Pix {
		c.Pix[i] = col
	}
}

func (c *Canvas) Px(x, y int, col uint16) {
	if x >= 0 && y >= 0 && x < c.W && y < c.H {
		c.Pix[y*c.W+x] = col
	}
}

func (c *Canvas) FillRect(x, y, w, h int, col uint16) {
	for yy := y; yy < y+h; yy++ {
		for xx := x; xx < x+w; xx++ {
			c.Px(xx, yy, col)
		}
	}
}

func (c *Canvas) Rect(x, y, w, h int, col uint16) {
	c.FillRect(x, y, w, 1, col)
	c.FillRect(x, y+h-1, w, 1, col)
	c.FillRect(x, y, 1, h, col)
	c.FillRect(x+w-1, y, 1, h, col)
}

// Mix blends every pixel toward col by f (0 = unchanged, 1 = all col).
func (c *Canvas) Mix(col uint16, f float64) {
	if f <= 0 {
		return
	}
	if f > 1 {
		f = 1
	}
	tr, tg, tb := float64(col>>11&31), float64(col>>5&63), float64(col&31)
	for i, p := range c.Pix {
		r := float64(p>>11&31)*(1-f) + tr*f
		gr := float64(p>>5&63)*(1-f) + tg*f
		b := float64(p&31)*(1-f) + tb*f
		c.Pix[i] = uint16(r+0.5)<<11 | uint16(gr+0.5)<<5 | uint16(b+0.5)
	}
}

// Line draws a 1px line (Bresenham).
func (c *Canvas) Line(x0, y0, x1, y1 int, col uint16) {
	dx, dy := x1-x0, y1-y0
	sx, sy := 1, 1
	if dx < 0 {
		dx, sx = -dx, -1
	}
	if dy < 0 {
		dy, sy = -dy, -1
	}
	err := dx - dy
	for {
		c.Px(x0, y0, col)
		if x0 == x1 && y0 == y1 {
			return
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x0 += sx
		}
		if e2 < dx {
			err += dx
			y0 += sy
		}
	}
}

// Circle draws a 1px circle outline (midpoint algorithm).
func (c *Canvas) Circle(cx, cy, r int, col uint16) {
	x, y, d := r, 0, 1-r
	for x >= y {
		for _, p := range [8][2]int{{x, y}, {y, x}, {-y, x}, {-x, y}, {-x, -y}, {-y, -x}, {y, -x}, {x, -y}} {
			c.Px(cx+p[0], cy+p[1], col)
		}
		y++
		if d < 0 {
			d += 2*y + 1
		} else {
			x--
			d += 2*(y-x) + 1
		}
	}
}

func (c *Canvas) FillCircle(cx, cy, r int, col uint16) {
	for y := -r; y <= r; y++ {
		for x := -r; x <= r; x++ {
			if x*x+y*y <= r*r {
				c.Px(cx+x, cy+y, col)
			}
		}
	}
}

// FillTriangle fills the triangle (x0,y0) (x1,y1) (x2,y2).
func (c *Canvas) FillTriangle(x0, y0, x1, y1, x2, y2 int, col uint16) {
	minX, maxX := min(x0, x1, x2), max(x0, x1, x2)
	minY, maxY := min(y0, y1, y2), max(y0, y1, y2)
	edge := func(ax, ay, bx, by, px, py int) int { return (bx-ax)*(py-ay) - (by-ay)*(px-ax) }
	area := edge(x0, y0, x1, y1, x2, y2)
	if area == 0 {
		c.Line(x0, y0, x1, y1, col)
		c.Line(x1, y1, x2, y2, col)
		return
	}
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			w0, w1, w2 := edge(x1, y1, x2, y2, x, y), edge(x2, y2, x0, y0, x, y), edge(x0, y0, x1, y1, x, y)
			if (w0 >= 0 && w1 >= 0 && w2 >= 0) || (w0 <= 0 && w1 <= 0 && w2 <= 0) {
				c.Px(x, y, col)
			}
		}
	}
}

// Arc fills the ring sector between radii rInner and rOuter (inclusive) from
// angle start to end, in degrees measured clockwise from 3 o'clock (screen
// coordinates, y down), like LovyanGFX's drawArc/fillArc. Angles may be
// negative or above 360; the sector runs clockwise from start to end.
func (c *Canvas) Arc(cx, cy, rOuter, rInner int, start, end float64, col uint16) {
	norm := func(a float64) float64 { return math.Mod(math.Mod(a, 360)+360, 360) }
	s, e := norm(start), norm(end)
	in := func(a float64) bool {
		if s <= e {
			return a >= s && a <= e
		}
		return a >= s || a <= e
	}
	ro2, ri2 := rOuter*rOuter, rInner*rInner
	for y := -rOuter; y <= rOuter; y++ {
		for x := -rOuter; x <= rOuter; x++ {
			d2 := x*x + y*y
			if d2 > ro2 || d2 < ri2 {
				continue
			}
			if in(norm(math.Atan2(float64(y), float64(x)) * 180 / math.Pi)) {
				c.Px(cx+x, cy+y, col)
			}
		}
	}
}

// Text draws s with the 5x7 font at an integer scale and returns the width
// drawn. (x, y) is the top-left of the first glyph cell.
func (c *Canvas) Text(x, y int, s string, scale int, col uint16) int {
	x0 := x
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch < 0x20 || ch > 0x7E {
			ch = '?'
		}
		g := &font5x7[ch-0x20]
		for cx := 0; cx < 5; cx++ {
			bits := g[cx]
			for cy := 0; cy < 8; cy++ {
				if bits&(1<<cy) != 0 {
					c.FillRect(x+cx*scale, y+cy*scale, scale, scale, col)
				}
			}
		}
		x += 6 * scale
	}
	return x - x0
}

// TextW is the pixel width Text would draw.
func TextW(s string, scale int) int { return len(s) * 6 * scale }

// TextR draws s right-aligned so it ends at x.
func (c *Canvas) TextR(x, y int, s string, scale int, col uint16) {
	c.Text(x-TextW(s, scale), y, s, scale, col)
}

// Image converts the canvas to an RGBA image, optionally enlarged by an
// integer factor (used for PNG previews and screenshots).
func (c *Canvas) Image(scale int) *image.RGBA {
	if scale < 1 {
		scale = 1
	}
	img := image.NewRGBA(image.Rect(0, 0, c.W*scale, c.H*scale))
	for y := 0; y < c.H*scale; y++ {
		for x := 0; x < c.W*scale; x++ {
			p := c.Pix[(y/scale)*c.W+x/scale]
			r := uint8(p>>11&31) << 3
			g := uint8(p>>5&63) << 2
			b := uint8(p&31) << 3
			o := img.PixOffset(x, y)
			img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = r|r>>5, g|g>>6, b|b>>5, 255
		}
	}
	return img
}
