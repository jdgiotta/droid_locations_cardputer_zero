package display

import (
	"strings"
	"testing"

	"droidbeacon/internal/gfx"
)

func TestOpenFBRejectsBadRotation(t *testing.T) {
	for _, r := range []int{45, 91, 360, -2} {
		_, err := OpenFB("/nonexistent", r)
		if err == nil || !strings.Contains(err.Error(), "invalid rotation") {
			t.Errorf("rotate=%d: want invalid rotation error, got %v", r, err)
		}
	}
}

func testFB(rot int) *FB {
	w, h := gfx.ScreenW, gfx.ScreenH
	if rot == 90 || rot == 270 {
		w, h = h, w
	}
	return &FB{w: w, h: h, bpp: 16, stride: w * 2, rot: rot,
		rOff: 11, gOff: 5, bOff: 0, rLen: 5, gLen: 6, bLen: 5,
		mem: make([]byte, w*h*2), prev: make([]byte, w*h*2), first: true}
}

// The direct-copy fast path (rotation 0, native RGB565) must write exactly
// what the general per-pixel path writes.
func TestPresentFastPathMatchesGeneral(t *testing.T) {
	c := gfx.NewCanvas(gfx.ScreenW, gfx.ScreenH)
	for i := range c.Pix {
		c.Pix[i] = uint16(i*2654435761>>7) ^ uint16(i)
	}
	fast := testFB(0)
	if err := fast.Present(c); err != nil {
		t.Fatal(err)
	}
	for cy := 0; cy < c.H; cy++ {
		for cx := 0; cx < c.W; cx++ {
			x, y := fast.dst(cx, cy)
			v := fast.pixel(c.Pix[cy*c.W+cx])
			o := y*fast.stride + x*2
			if fast.mem[o] != byte(v) || fast.mem[o+1] != byte(v>>8) {
				t.Fatalf("pixel (%d,%d) differs", cx, cy)
			}
		}
	}
	// A second, unchanged frame writes nothing new; a rotated one still works.
	if err := fast.Present(c); err != nil {
		t.Fatal(err)
	}
	rot := testFB(90)
	if err := rot.Present(c); err != nil {
		t.Fatal(err)
	}
	x, y := rot.dst(5, 7)
	if o := y*rot.stride + x*2; rot.mem[o] != byte(c.Pix[7*c.W+5]) {
		t.Error("rotated path wrong")
	}
}
