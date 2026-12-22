package app

import (
	"fmt"
	"math"
	"math/rand/v2"
	"time"

	"droidbeacon/internal/beacon"
	"droidbeacon/internal/gfx"
	"droidbeacon/internal/input"
)

// Palette (shared with the other packages through gfx).
var (
	colWhite  = gfx.White
	colGray   = gfx.Gray
	colDim    = gfx.Dim
	colCyan   = gfx.Cyan
	colAmber  = gfx.Amber
	colGreen  = gfx.Green
	colRed    = gfx.Red
	colHeader = gfx.Header
	colSel    = gfx.Sel
	colBg     = gfx.Bg
)

const (
	headerH = 20
	footerY = gfx.ScreenH - 12
)

// Render draws the current screen into c.
func (a *App) Render(c *gfx.Canvas) {
	c.Clear(colBg)
	switch a.screen {
	case ScreenSplash:
		a.drawSplash(c)
	case ScreenJump:
		a.drawJump(c)
	case ScreenMenu:
		a.drawMenu(c)
	case ScreenBroadcast:
		a.drawBroadcast(c)
	case ScreenScan:
		a.drawScan(c)
	case ScreenDetail:
		a.drawDetail(c)
	}
	if a.exitHolding {
		a.drawExitBar(c)
	}
}

// drawExitBar covers the top of the screen while Esc is held, with a strip
// that fills until the app exits.
func (a *App) drawExitBar(c *gfx.Canvas) {
	const msg = "Hold ESC to Exit"
	c.FillRect(0, 0, gfx.ScreenW, headerH, colRed)
	c.Text((gfx.ScreenW-gfx.TextW(msg, 2))/2, 3, msg, 2, colWhite)
	f := float64(a.now().Sub(a.exitHoldAt)) / float64(input.ExitAfter-input.ExitWarnAfter)
	if f > 1 {
		f = 1
	}
	c.FillRect(0, headerH, gfx.ScreenW, 3, colBg)
	c.FillRect(0, headerH, int(f*gfx.ScreenW), 3, colWhite)
}

func header(c *gfx.Canvas, title string, right string) {
	c.FillRect(0, 0, gfx.ScreenW, headerH, colHeader)
	c.FillRect(0, headerH, gfx.ScreenW, 1, colCyan)
	c.Text(6, 3, title, 2, colCyan)
	if right != "" {
		c.TextR(gfx.ScreenW-6, 6, right, 1, colGray)
	}
}

func footer(c *gfx.Canvas, s string) {
	c.FillRect(0, footerY-2, gfx.ScreenW, 1, colDim)
	c.Text(4, footerY+1, s, 1, colGray)
}

// rings draws concentric "broadcast" rings; phase animates them outward.
func rings(c *gfx.Canvas, cx, cy, maxR, frame, nFrames int, col uint16) {
	for i := 0; i < 3; i++ {
		f := (frame + i*nFrames/3) % nFrames
		r := 3 + f*(maxR-3)/(nFrames-1)
		c.Circle(cx, cy, r, col)
		if r > 4 {
			c.Circle(cx, cy, r-1, col)
		}
	}
	c.FillCircle(cx, cy, 3, col)
}

func (a *App) frame() int {
	return int(a.now().Sub(a.started)/splashFrameDur) % splashFrames
}

// star is one point of the hyperspace starfield: a fixed direction from the
// centre and a phase that offsets it along its path.
type star struct{ cos, sin, phase float64 }

const starCount = 80

var starfield = func() [starCount]star {
	rng := rand.New(rand.NewPCG(42, 1977))
	var out [starCount]star
	for i := range out {
		ang := rng.Float64() * 2 * math.Pi
		out[i] = star{math.Cos(ang), math.Sin(ang), rng.Float64()}
	}
	return out
}()

// drawLightspeed draws the white starfield for progress u in [0,1]: stars drift
// outward, then accelerate into long streaks. It is a pure function of u, so
// it needs no state and is easy to test. At u = 0 the stars sit exactly where
// drawTwinkle puts them, so the jump continues from the title screen.
func drawLightspeed(c *gfx.Canvas, u float64) {
	const cx, cy = gfx.ScreenW / 2, gfx.ScreenH / 2
	travel := 0.35*u + 5.0*u*u*u // distance along each path: slow, then very fast
	warp := u * u                // streak length grows with speed
	for _, st := range starfield {
		p := math.Mod(st.phase+travel, 1)
		head := starRadius(p)
		tail := head - (1.5 + warp*90*p)
		if tail < 3 {
			tail = 3
		}
		if head <= tail {
			continue
		}
		v := uint8(90 + 165*(0.25+0.75*p))
		c.Line(cx+int(st.cos*tail), cy+int(st.sin*tail), cx+int(st.cos*head), cy+int(st.sin*head), gfx.RGB(v, v, v))
	}
}

func starRadius(p float64) float64 { return 6 + p*p*200 }

// drawTwinkle draws the resting starfield behind the title screen: single
// points that fade in and out.
func drawTwinkle(c *gfx.Canvas, t float64) {
	const cx, cy = gfx.ScreenW / 2, gfx.ScreenH / 2
	for _, st := range starfield {
		r := starRadius(st.phase)
		b := 0.55 + 0.45*math.Sin(t*2+st.phase*2*math.Pi*3)
		v := uint8(30 + 170*b*(0.3+0.7*st.phase))
		c.Px(cx+int(st.cos*r), cy+int(st.sin*r), gfx.RGB(v, v, v))
	}
}

// title draws the logo text at brightness f (0..1) with an outline so it stays
// readable over stars.
func drawTitle(c *gfx.Canvas, f float64) {
	t := "DROID BEACON"
	x, y := (gfx.ScreenW-gfx.TextW(t, 3))/2, 60
	for _, d := range [8][2]int{{-2, -2}, {0, -2}, {2, -2}, {-2, 0}, {2, 0}, {-2, 2}, {0, 2}, {2, 2}} {
		c.Text(x+d[0], y+d[1], t, 3, colBg)
	}
	v := uint8(255 * f)
	c.Text(x, y, t, 3, gfx.RGB(v, v, v))
}

func (a *App) drawSplash(c *gfx.Canvas) {
	now := a.now()
	drawTwinkle(c, float64(now.Sub(a.started))/float64(time.Second))
	drawTitle(c, 1)
	for i, line := range []struct {
		s   string
		col uint16
	}{{"Galaxy's Edge locations", colGray}, {"Cardputer Zero", colAmber}} {
		x, y := (gfx.ScreenW-gfx.TextW(line.s, 1))/2, 100+i*13
		c.FillRect(x-4, y-2, gfx.TextW(line.s, 1)+8, 12, colBg)
		c.Text(x, y, line.s, 1, line.col)
	}
	if now.Sub(a.enteredAt)/(500*time.Millisecond)%2 == 0 { // blink
		s := "PRESS ANY KEY"
		c.Text((gfx.ScreenW-gfx.TextW(s, 1))/2, 148, s, 1, colCyan)
	}
	if a.Version != "" {
		c.TextR(gfx.ScreenW-4, gfx.ScreenH-11, "v"+a.Version, 1, colGray)
	}
	// Which radio and HCI channel we got: "hci0 (exclusive)", "hci0 (shared)",
	// "no radio" or "simulator".
	c.Text(4, gfx.ScreenH-11, a.radio.Name(), 1, colGray)
}

// drawJump plays the hyperspace jump after the title screen: the title fades
// out while the stars accelerate, then the screen flashes white into the menu.
func (a *App) drawJump(c *gfx.Canvas) {
	u := float64(a.now().Sub(a.enteredAt)) / float64(jumpDuration)
	if u > 1 {
		u = 1
	}
	drawLightspeed(c, u)
	if u < 0.3 {
		drawTitle(c, 1-u/0.3)
	}
	if u > 0.8 {
		c.Mix(gfx.White, (u-0.8)/0.2)
	}
}

func (a *App) drawMenu(c *gfx.Canvas) {
	header(c, "DROID BEACON", fmt.Sprintf("%d beacons", len(beacon.Beacons)))
	const rowH, rows = 17, 7
	top := 0
	if a.cursor >= rows {
		top = a.cursor - rows + 1
	}
	for i := 0; i < rows && top+i < len(beacon.Beacons); i++ {
		idx := top + i
		y := headerH + 4 + i*rowH
		fg := colWhite
		if idx == a.cursor {
			c.FillRect(0, y-1, gfx.ScreenW-6, rowH-1, colSel)
			c.Text(4, y, ">", 2, colCyan)
		}
		c.Text(22, y, fmt.Sprintf("%d", idx+1), 2, colAmber)
		c.Text(40, y, beacon.Beacons[idx].Name, 2, fg)
		if n := a.counts[idx]; n > 0 {
			c.TextR(gfx.ScreenW-10, y+4, fmt.Sprintf("x%d", n), 1, colGreen)
		}
	}
	// scrollbar
	if len(beacon.Beacons) > rows {
		trackH := rows*rowH - 2
		barH := trackH * rows / len(beacon.Beacons)
		barY := headerH + 3 + (trackH-barH)*top/(len(beacon.Beacons)-rows)
		c.FillRect(gfx.ScreenW-4, headerH+3, 2, trackH, colDim)
		c.FillRect(gfx.ScreenW-4, barY, 2, barH, colCyan)
	}
	if a.ScannerEnabled {
		a.drawFooter(c, "OK open  1-9 jump  s scan  hold Esc exit")
	} else {
		a.drawFooter(c, "OK open  1-9 jump  hold Esc exit")
	}
}

func (a *App) drawFooter(c *gfx.Canvas, hint string) {
	if a.status != "" {
		footer(c, "")
		c.Text(4, footerY+1, clip(a.status, 52), 1, colRed)
		return
	}
	footer(c, hint)
}

func (a *App) drawBroadcast(c *gfx.Canvas) {
	b := beacon.Beacons[a.current]
	header(c, fmt.Sprintf("BEACON %d/%d", a.current+1, len(beacon.Beacons)), "")
	c.Text(8, 30, clip(b.Name, 24), 2, colWhite)

	if a.broadcasting {
		c.Text(8, 56, "BROADCASTING", 2, colGreen)
		rings(c, 275, 80, 24, a.frame(), splashFrames, colCyan)
	} else {
		c.Text(8, 56, "Stopped", 2, colGray)
		c.Circle(275, 80, 3, colDim)
	}
	c.Text(8, 80, fmt.Sprintf("Broadcasts: %d", a.counts[a.current]), 2, colAmber)

	c.Text(8, 108, "ADV", 1, colGray)
	c.Text(32, 108, hexSpaced(b.Adv), 1, colCyan)
	if _, m, ok := beacon.FindMfg(b.Adv); ok {
		c.Text(8, 122, "MFG 83 01 (0x0183) +", 1, colGray)
		c.Text(8, 134, hexSpaced(m), 1, colWhite)
	}
	if a.broadcasting {
		a.drawFooter(c, "OK stop  Bksp back")
	} else {
		a.drawFooter(c, "OK start  < > prev/next  Bksp back")
	}
}

func tagColor(t beacon.Tag) uint16 {
	switch t {
	case beacon.TagNew:
		return colAmber
	case beacon.TagKnown:
		return colGreen
	case beacon.TagDroid:
		return colCyan
	}
	return colGray
}

func (a *App) drawScan(c *gfx.Canvas) {
	mode := "passive"
	if a.active {
		mode = "active"
	}
	v := a.visible()
	header(c, "BLE SCAN", fmt.Sprintf("%s|%s|%d/%d", mode, a.filter, len(v), len(a.log.items)))
	const rowH, rows = 26, 5
	if len(v) == 0 {
		c.Text(8, 50, "Listening...", 2, colGray)
		c.Text(8, 74, "Walk near the beacons and", 1, colDim)
		c.Text(8, 86, "new signals show up here.", 1, colDim)
	}
	top := 0
	if a.selPos >= rows {
		top = a.selPos - rows + 1
	}
	for i := 0; i < rows && top+i < len(v); i++ {
		pos := top + i
		s := v[pos]
		y := headerH + 3 + i*rowH
		if pos == a.selPos {
			c.FillRect(0, y-2, gfx.ScreenW, rowH-1, colSel)
		}
		x := 4
		x += c.Text(x, y, fmt.Sprintf("%-5s", s.Tag), 2, tagColor(s.Tag)) + 6
		comp := beacon.CompanyName(s.Company, s.HasCompany)
		x += c.Text(x, y, comp, 2, colWhite) + 6
		c.TextR(gfx.ScreenW-6, y, fmt.Sprintf("%d x%d", s.RSSI, s.Count), 2, colGray)
		c.Text(4, y+16, clip(hexSpaced(s.Data), 52), 1, colGray)
	}
	a.drawFooter(c, "OK detail f filter a mode c clear Bksp")
}

func (a *App) drawDetail(c *gfx.Canvas) {
	s := a.detail
	if s == nil {
		a.goTo(ScreenScan)
		return
	}
	header(c, fmt.Sprintf("%s %s", s.Tag, beacon.CompanyName(s.Company, s.HasCompany)), "")
	now := a.now()
	y := 26
	line := func(col uint16, f string, args ...any) {
		c.Text(6, y, fmt.Sprintf(f, args...), 1, col)
		y += 11
	}
	line(colWhite, "addr %s (type %d)", fmtAddr(s.Addr), s.AddrType)
	line(colWhite, "rssi %d (max %d)  seen x%d", s.RSSI, s.RSSIMax, s.Count)
	line(colGray, "first %ds ago, last %ds ago", int(now.Sub(s.First).Seconds()), int(now.Sub(s.Last).Seconds()))
	if s.HasCompany {
		line(colGray, "company %s", beacon.Hex4(s.Company))
		y += 3
		c.Text(6, y, "MFG DATA", 1, colAmber)
		y += 11
		for _, ln := range wrapHex(s.Mfg, 17) {
			line(colCyan, "%s", ln)
		}
	}
	y += 3
	c.Text(6, y, "FULL PAYLOAD", 1, colAmber)
	y += 11
	for i, ln := range wrapHex(s.Data, 17) {
		if i >= 3 {
			break
		}
		line(colWhite, "%s", ln)
	}
	switch {
	case a.testing:
		footer(c, "")
		c.Text(4, footerY+1, "TEST BROADCASTING  b/Bksp: stop", 1, colGreen)
	default:
		a.drawFooter(c, "b test-broadcast (Disney only)  Bksp back")
	}
}

// -------------------------------------------------------------------- utils

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func hexSpaced(b []byte) string {
	out := make([]byte, 0, len(b)*3)
	for i, v := range b {
		if i > 0 {
			out = append(out, ' ')
		}
		out = append(out, "0123456789ABCDEF"[v>>4], "0123456789ABCDEF"[v&15])
	}
	return string(out)
}

func wrapHex(b []byte, per int) []string {
	var out []string
	for i := 0; i < len(b); i += per {
		j := i + per
		if j > len(b) {
			j = len(b)
		}
		out = append(out, hexSpaced(b[i:j]))
	}
	return out
}
