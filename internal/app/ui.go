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
	colWhite = gfx.White
	colGray  = gfx.Gray
	colDim   = gfx.Dim
	colCyan  = gfx.Cyan
	colAmber = gfx.Amber
	colGreen = gfx.Green
	colRed   = gfx.Red
	colSel   = gfx.Sel
	colBg    = gfx.Bg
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

// Colours of the title bar, menu and footer, matching the Cardputer ADV version.
var (
	colTitle     = gfx.RGB(255, 225, 0)   // header title
	colTitleInfo = gfx.RGB(255, 190, 90)  // header right-hand text, selected badge
	colRule      = gfx.RGB(0, 200, 255)   // header underline, scrollbar thumb
	colIconCore  = gfx.RGB(200, 245, 255) // header beacon icon, key-chip text
	colRowSel    = gfx.RGB(0, 55, 85)     // menu highlight
	colRowText   = gfx.RGB(150, 175, 200) // unselected menu names
	colBadgeLine = gfx.RGB(60, 80, 100)   // unselected number badge outline
	colBadgeText = gfx.RGB(130, 150, 170) // unselected number badge digit
	colTrack     = gfx.RGB(25, 35, 50)    // scrollbar track
	colFootBg    = gfx.RGB(8, 14, 22)     // footer bar
	colFootLine  = gfx.RGB(30, 50, 70)    // footer top rule
	colChip      = gfx.RGB(40, 60, 80)    // key-hint chip
	colHint      = gfx.RGB(110, 130, 150) // key-hint label
)

// header draws the title bar: a pulsing beacon icon, the title in yellow and
// optional right-hand text in amber, over black with a cyan underline.
func (a *App) header(c *gfx.Canvas, title string, right string) {
	c.FillRect(0, 0, gfx.ScreenW, headerH, gfx.Black) // keep stars out of the title bar
	c.FillRect(0, headerH-1, gfx.ScreenW, 1, colRule)

	// mini beacon icon: a dot with pulsing waves either side
	const ix, iy = 11, headerH / 2
	wave := dimRGB(0, 200, 255, 120+triangle64(a.now().Sub(a.started).Milliseconds()/20)*4)
	c.Arc(ix, iy, 6, 5, 300, 60, wave)
	c.Arc(ix, iy, 6, 5, 120, 240, wave)
	c.FillCircle(ix, iy, 2, colIconCore)

	titleRight := gfx.ScreenW - 4
	if right != "" {
		c.TextR(gfx.ScreenW-6, 6, right, 1, colTitleInfo)
		titleRight = gfx.ScreenW - 6 - gfx.TextW(right, 1) - 6
	}
	c.Text(22, 3, clip(title, (titleRight-22)/gfx.TextW("W", 2)), 2, colTitle)
}

// footer draws the dark key-legend bar with plain text.
func footer(c *gfx.Canvas, s string) {
	footerBar(c)
	c.Text(4, footerY+1, s, 1, colHint)
}

func footerBar(c *gfx.Canvas) {
	c.FillRect(0, footerY-2, gfx.ScreenW, gfx.ScreenH-footerY+2, colFootBg)
	c.FillRect(0, footerY-2, gfx.ScreenW, 1, colFootLine)
}

// keyHints draws key chips with labels, e.g. [ok] open, left to right.
func keyHints(c *gfx.Canvas, pairs ...string) {
	footerBar(c)
	x := 4
	for i := 0; i+1 < len(pairs); i += 2 {
		key, label := pairs[i], pairs[i+1]
		kw := gfx.TextW(key, 1) + 5
		c.FillRect(x, footerY-1, kw, 11, colChip)
		c.Text(x+3, footerY+1, key, 1, colIconCore)
		x += kw + 3
		c.Text(x, footerY+1, label, 1, colHint)
		x += gfx.TextW(label, 1) + 8
	}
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
	// Distance along each path: slow, then fast. Kept low enough that a star
	// moves under ~10% of its path per frame; faster than that and stars
	// appear to teleport instead of streaking. The long streaks sell the speed.
	travel := func(u float64) float64 { return 0.35*u + 1.6*u*u*u }
	// Path covered during one frame, so each streak also spans the motion since
	// the previous frame (motion blur) and the movement reads as continuous.
	step := travel(u) - travel(math.Max(0, u-float64(FastFrame)/float64(jumpDuration)))
	warp := u * u // streak length grows with speed
	for _, st := range starfield {
		p := math.Mod(st.phase+travel(u), 1)
		head := starRadius(p)
		tail := head - (1.5 + warp*90*p)
		if prev := p - step; prev >= 0 { // no trail back across a wrap to the centre
			tail = math.Min(tail, starRadius(prev))
		}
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
	drawTwinkle(c, float64(a.now().Sub(a.started))/float64(time.Second))
	a.header(c, "SELECT BEACON", fmt.Sprintf("%d/%d", a.cursor+1, len(beacon.Beacons)))

	const rowH, rows = 19, 7
	top := 0
	if a.cursor >= rows {
		top = a.cursor - rows + 1
	}
	for i := 0; i < rows && top+i < len(beacon.Beacons); i++ {
		idx := top + i
		y := headerH + i*rowH
		cy := y + rowH/2
		sel := idx == a.cursor
		if sel {
			c.FillRect(2, y+1, gfx.ScreenW-12, rowH-2, colRowSel)
		}

		// number badge (1-9 are hotkeys); a green dot marks beacons used this session
		num := fmt.Sprintf("%d", idx+1)
		if sel {
			roundRect(c, 6, cy-7, 18, 15, colTitleInfo, true)
			c.Text(6+(18-gfx.TextW(num, 2))/2+1, cy-6, num, 2, gfx.Black)
		} else {
			roundRect(c, 6, cy-7, 18, 15, colBadgeLine, false)
			c.Text(6+(18-gfx.TextW(num, 2))/2+1, cy-6, num, 2, colBadgeText)
		}
		if a.counts[idx] > 0 {
			c.FillCircle(23, cy-6, 2, colGreen)
		}

		fg := colRowText
		if sel {
			fg = colWhite
		}
		c.Text(32, cy-6, clip(beacon.Beacons[idx].Name, 23), 2, fg)
	}

	// scrollbar
	if len(beacon.Beacons) > rows {
		trackY, trackH := headerH+2, rows*rowH-4
		thumbH := max(8, trackH*rows/len(beacon.Beacons))
		thumbY := trackY + (trackH-thumbH)*top/(len(beacon.Beacons)-rows)
		c.FillRect(gfx.ScreenW-6, trackY, 3, trackH, colTrack)
		c.FillRect(gfx.ScreenW-6, thumbY, 3, thumbH, colRule)
	}

	if a.status != "" {
		a.drawFooter(c, "")
		return
	}
	if a.ScannerEnabled {
		keyHints(c, ";.", "move", "ok", "open", "1-9", "jump", "s", "scan", "hold esc", "exit")
	} else {
		keyHints(c, ";.", "move", "ok", "open", "1-9", "jump", "hold esc", "exit")
	}
}

// roundRect draws a w x h rectangle with its corner pixels cut off.
func roundRect(c *gfx.Canvas, x, y, w, h int, col uint16, fill bool) {
	if fill {
		c.FillRect(x+1, y, w-2, h, col)
		c.FillRect(x, y+1, w, h-2, col)
		return
	}
	c.FillRect(x+1, y, w-2, 1, col)
	c.FillRect(x+1, y+h-1, w-2, 1, col)
	c.FillRect(x, y+1, 1, h-2, col)
	c.FillRect(x+w-1, y+1, 1, h-2, col)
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
	a.header(c, fmt.Sprintf("BEACON %d/%d", a.current+1, len(beacon.Beacons)), "")
	c.Text(8, 30, clip(b.Name, 24), 2, colWhite)

	if a.broadcasting {
		c.Text(8, 56, "BROADCASTING", 2, colGreen)
	} else {
		c.Text(8, 56, "Stopped", 2, colGray)
	}
	c.Text(8, 80, fmt.Sprintf("Broadcasts: %d", a.counts[a.current]), 2, colAmber)
	drawDish(c, 268, 82, a.broadcasting, a.now().Sub(a.started))

	c.Text(8, 116, "ADV", 1, colGray)
	c.Text(32, 116, hexSpaced(b.Adv), 1, colCyan)
	if _, m, ok := beacon.FindMfg(b.Adv); ok {
		c.Text(8, 128, "MFG 83 01 (0x0183) +", 1, colGray)
		c.Text(8, 140, hexSpaced(m), 1, colWhite)
	}
	if a.broadcasting {
		a.drawFooter(c, "OK stop  Bksp back")
	} else {
		a.drawFooter(c, "OK start  < > prev/next  Bksp back")
	}
}

// dimRGB scales an RGB colour by level/255 (clamped), for fading waves.
func dimRGB(r, g, b uint8, level int) uint16 {
	level = max(0, min(255, level))
	sc := func(v uint8) uint8 { return uint8(int(v) * level / 255) }
	return gfx.RGB(sc(r), sc(g), sc(b))
}

// triangle64 ramps 0..31..0 over 64 steps (pulse helper).
func triangle64(step int64) int {
	p := int(step % 64)
	if p < 32 {
		return p
	}
	return 63 - p
}

// drawDish draws a satellite dish aimed up-right, ported from the Cardputer
// ADV version and scaled ~4/3 for the larger screen. (cx, cy) is the centre
// of the bowl's curvature; green waves radiate from the feed horn only while
// broadcasting.
func drawDish(c *gfx.Canvas, cx, cy int, on bool, t time.Duration) {
	const (
		R    = 20    // bowl radius
		aim  = -45.0 // direction the dish faces (screen degrees)
		back = aim + 180
	)
	at := func(r, deg float64) (int, int) {
		rad := deg * math.Pi / 180
		return cx + int(r*math.Cos(rad)), cy + int(r*math.Sin(rad))
	}
	body, shade := gfx.RGB(80, 88, 96), gfx.RGB(45, 50, 56)
	if on {
		body, shade = gfx.RGB(180, 195, 210), gfx.RGB(90, 105, 120)
	}
	rimAx, rimAy := at(R, back-60)
	rimBx, rimBy := at(R, back+60)
	backX, backY := at(R, back)
	feedX, feedY := at(5, aim)

	// stand
	footY := backY + 12
	c.FillTriangle(backX, backY, backX-9, footY, backX+9, footY, shade)
	c.FillRect(backX-13, footY, 28, 4, body)

	// bowl: filled face, then a thick shell along the back
	c.FillTriangle(rimAx, rimAy, rimBx, rimBy, backX, backY, shade)
	c.Arc(cx, cy, R, R-4, back-60, back+60, body)
	c.Line(rimAx, rimAy, rimBx, rimBy, body)

	// feed struts + horn
	c.Line(rimAx, rimAy, feedX, feedY, body)
	c.Line(rimBx, rimBy, feedX, feedY, body)
	c.Line(backX, backY, feedX, feedY, body)

	if !on {
		c.FillCircle(feedX, feedY, 3, gfx.RGB(60, 60, 60))
		return
	}
	ms := t.Milliseconds()
	pulse := triangle64(ms / 15)
	c.FillCircle(feedX, feedY, 4, dimRGB(0, 255, 80, 140+pulse*3))

	// radiating waves
	const waves, rMin, rMax = 3, 8, 40
	const span = rMax - rMin
	for k := 0; k < waves; k++ {
		r := rMin + int((ms/30+int64(k*span/waves))%span)
		level := 255 - (r-rMin)*220/span
		c.Arc(feedX, feedY, r, r-2, aim-35, aim+35, dimRGB(0, 255, 80, level))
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
	a.header(c, "BLE SCAN", fmt.Sprintf("%s|%s|%d/%d", mode, a.filter, len(v), len(a.log.items)))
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
	a.header(c, fmt.Sprintf("%s %s", s.Tag, beacon.CompanyName(s.Company, s.HasCompany)), "")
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
