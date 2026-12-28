//go:build windows && amd64

package screenosd

import (
	"fmt"
	"image"
	"strings"
	"unicode/utf16"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

const (
	keyColor = 0xff00ff
	ink      = 0x0e1724
	paper    = 0xf5f8ff
	accent   = 0x63edce
)

var solidBrush = windows.NewLazySystemDLL("gdi32.dll").NewProc("CreateSolidBrush")

func colorRef(rgb uint32) win.COLORREF { return win.COLORREF(rgb>>16 | rgb&0xff00 | (rgb&0xff)<<16) }

type canvas struct {
	badge  string
	dc     win.HDC
	screen image.Point
	failed bool
}

func (c *canvas) u(v int) int { return (v*min(max(c.screen.Y, 810), 2160) + 540) / 1080 }

func (c *canvas) box(r image.Rectangle, radius int, rgb uint32) {
	if r.Empty() {
		return
	}
	b, _, _ := solidBrush.Call(uintptr(colorRef(rgb)))
	if b == 0 {
		c.failed = true
		return
	}
	old := win.SelectObject(c.dc, win.HGDIOBJ(b))
	ok := win.RoundRect(c.dc, int32(r.Min.X), int32(r.Min.Y), int32(r.Max.X+1), int32(r.Max.Y+1), int32(radius*2), int32(radius*2))
	win.SelectObject(c.dc, old)
	win.DeleteObject(win.HGDIOBJ(b))
	if !ok {
		c.failed = true
	}
}

// Keep all drawing on the message thread. The only external strings drawn
// here are bounded plain text. DrawText cannot interpret ampersands as keys.
func (c *canvas) font(height, weight int) func() {
	lf := win.LOGFONT{LfHeight: -int32(c.u(height)), LfWeight: int32(weight), LfQuality: 4, LfCharSet: 1}
	copy(lf.LfFaceName[:], utf16.Encode([]rune("Microsoft JhengHei UI")))
	f := win.CreateFontIndirect(&lf)
	if f == 0 {
		c.failed = true
		return func() {}
	}
	old := win.SelectObject(c.dc, win.HGDIOBJ(f))
	return func() { win.SelectObject(c.dc, old); win.DeleteObject(win.HGDIOBJ(f)) }
}
func (c *canvas) width(s string) int {
	if s == "" {
		return 0
	}
	v := windows.StringToUTF16(s)
	var size win.SIZE
	if !win.GetTextExtentPoint32(c.dc, &v[0], int32(len(v)-1), &size) {
		c.failed = true
	}
	return int(size.CX)
}
func (c *canvas) text(r image.Rectangle, rgb uint32, s string, align uint32) {
	rect := win.RECT{Left: int32(r.Min.X), Top: int32(r.Min.Y), Right: int32(r.Max.X), Bottom: int32(r.Max.Y)}
	win.SetTextColor(c.dc, colorRef(rgb))
	if win.DrawTextEx(c.dc, windows.StringToUTF16Ptr(s), -1, &rect, align|win.DT_SINGLELINE|win.DT_NOPREFIX|win.DT_VCENTER|win.DT_END_ELLIPSIS, nil) == 0 {
		c.failed = true
	}
}

func (c *canvas) card(layer Layer, count int) image.Rectangle {
	a, note := layer.Layout, layer.Note
	pad, gap, line := c.u(19), c.u(12), c.u(29)
	w := min(c.u(472), c.screen.X-2*gap)
	var caption []string
	if text := layer.referenceCaption(); text != "" {
		reset := c.font(16, 500)
		caption = wrap(text, w-2*pad, 3, c.width)
		reset()
	}
	reset := c.font(20, 600)
	body := wrap(a.Summary, w-2*pad, 5, c.width)
	h := c.u(57) + len(body)*line + c.u(14)
	if len(caption) > 0 {
		h += c.u(14) + len(caption)*c.u(22)
	}
	r := cardBounds(a, c.screen, image.Pt(w, h), gap)
	x, y := r.Min.X, r.Min.Y
	c.box(r.Inset(-1), c.u(13), 0x060b13)
	c.box(r, c.u(12), 0x536a80)
	c.box(r.Inset(1), c.u(11), ink)
	top := y + c.u(14)
	c.box(image.Rect(x+pad, top, x+pad+c.u(38), top+c.u(26)), c.u(6), accent)
	for i, s := range body {
		start := y + c.u(55) + i*line
		c.text(image.Rect(x+pad, start, r.Max.X-pad, start+line), paper, s, 0)
	}
	reset()
	reset = c.font(16, 700)
	c.text(image.Rect(x+pad, top, x+pad+c.u(38), top+c.u(26)), ink, c.badge, win.DT_CENTER)
	c.text(image.Rect(x+pad+c.u(50), top, x+pad+c.u(140), top+c.u(26)), paper, "Codex", 0)
	reset()
	if len(caption) > 0 {
		reset = c.font(16, 500)
		start := y + c.u(62) + len(body)*line
		c.box(image.Rect(x+pad, start, r.Max.X-pad, start+1), 0, 0x536a80)
		start += c.u(7)
		for _, text := range caption {
			c.text(image.Rect(x+pad, start, r.Max.X-pad, start+c.u(22)), 0xb8c8d8, text, 0)
			start += c.u(22)
		}
		reset()
	}
	reset = c.font(15, 500)
	if !strings.HasPrefix(note, "追蹤") {
		if len(caption) > 0 {
			note = fmt.Sprintf("已定位 %d/%d", count, len(a.Tags))
		} else if count > 0 {
			note = fmt.Sprintf("%d 個標記", count)
		}
	}
	if note != "" {
		c.text(image.Rect(x+pad+c.u(130), top, r.Max.X-pad, top+c.u(26)), 0xa8bdce, note, win.DT_RIGHT)
	}
	reset()
	return r
}

func (c *canvas) outline(r image.Rectangle, w int, color uint32) {
	x, y, X, Y := r.Min.X, r.Min.Y, r.Max.X, r.Max.Y
	c.box(image.Rect(x, y, X, y+w), 0, color)
	c.box(image.Rect(x, Y-w, X, Y), 0, color)
	c.box(image.Rect(x, y, x+w, Y), 0, color)
	c.box(image.Rect(X-w, y, X, Y), 0, color)
}

func (c *canvas) draw(layer Layer) image.Rectangle {
	a, marks := layer.Layout, layer.Marks
	old := win.SelectObject(c.dc, win.GetStockObject(win.NULL_PEN))
	defer win.SelectObject(c.dc, old)
	win.SetBkMode(c.dc, 1)
	c.box(image.Rectangle{Max: c.screen}, 0, keyColor)
	var avoid []image.Rectangle
	for i, on := range marks {
		if on {
			avoid = append(avoid, a.Tags[i].Bounds(c.screen))
		}
	}
	var card image.Rectangle
	if a.Summary != "" {
		card = c.card(layer, len(avoid))
		avoid = append(avoid, card)
	}

	palette := []uint32{accent, 0xffcf67, 0xb9adff}
	reset := c.font(17, 700)
	defer reset()
	for i, on := range marks {
		if !on {
			continue
		}
		tag := a.Tags[i]
		color := palette[i]
		r := tag.Rect(c.screen)
		t := c.u(2)
		// A contrasting tab hugs one edge. Never move the measured target.
		height, pad, gap := c.u(34), c.u(12), c.u(4)
		width := min(c.screen.X-2*pad, c.width(tag.Label)+2*pad+height)
		x, y := r.Min.X-t, r.Min.Y-t
		right, bottom := r.Max.X+t, r.Max.Y+t
		preferred := []image.Point{{x, y - height - gap}, {x, bottom + gap}, {right - width, y - height - gap}, {right - width, bottom + gap}, {right + gap, y}, {x - gap - width, y}}
		if tag.Arrow {
			from, to := tag.Points(c.screen)
			c.arrow(from, to, color)
			preferred = arrowTabs(from, to, width, height, gap)
		} else {
			c.outline(r.Inset(-t-1), t+2, ink)
			c.outline(r.Inset(-t), t, color)
		}
		tab := place(c.screen, image.Pt(width, height), preferred, avoid, gap)
		avoid = append(avoid, tab)
		c.box(tab.Inset(-1), c.u(8), ink)
		c.box(tab, c.u(7), color)
		c.box(tab.Inset(1), c.u(6), ink)
		badge := tab
		badge.Max.X = tab.Min.X + height
		c.box(badge.Inset(c.u(4)), c.u(5), color)
		c.text(badge, ink, fmt.Sprint(i+1), win.DT_CENTER)
		title := tab
		title.Min.X = badge.Max.X
		c.text(title, paper, strings.TrimSpace(tag.Label), win.DT_CENTER)
	}
	return card
}

func Paint(h win.HWND, screen image.Point, layer *Layer, badge, banner string) (image.Rectangle, bool) {
	var card image.Rectangle
	var ps win.PAINTSTRUCT
	dc := win.BeginPaint(h, &ps)
	defer win.EndPaint(h, &ps)
	if dc == 0 || (layer == nil && banner == "") {
		return card, false
	}
	buf := win.CreateCompatibleDC(dc)
	if buf == 0 {
		return card, false
	}
	defer win.DeleteDC(buf)
	w, height := int32(screen.X), int32(screen.Y)
	bmp := win.CreateCompatibleBitmap(dc, w, height)
	if bmp == 0 {
		return card, false
	}
	defer win.DeleteObject(win.HGDIOBJ(bmp))
	old := win.SelectObject(buf, win.HGDIOBJ(bmp))
	defer win.SelectObject(buf, old)
	c := canvas{dc: buf, screen: screen, badge: badge}
	var avoid []image.Rectangle
	if layer != nil {
		card = c.draw(*layer)
		if !card.Empty() {
			avoid = append(avoid, card)
		}
		for i, on := range layer.Marks {
			if on {
				avoid = append(avoid, layer.Layout.Tags[i].Bounds(screen))
			}
		}
	} else {
		old := win.SelectObject(buf, win.GetStockObject(win.NULL_PEN))
		c.box(image.Rectangle{Max: screen}, 0, keyColor)
		win.SelectObject(buf, old)
	}
	if banner != "" {
		c.queueStrip(banner, avoid)
	}
	return card, !c.failed && win.BitBlt(dc, 0, 0, w, height, buf, 0, 0, win.SRCCOPY)
}

func (c *canvas) queueStrip(label string, avoid []image.Rectangle) image.Rectangle {
	old := win.SelectObject(c.dc, win.GetStockObject(win.NULL_PEN))
	defer win.SelectObject(c.dc, old)
	win.SetBkMode(c.dc, 1)
	reset := c.font(16, 600)
	defer reset()
	pad := c.u(12)
	w := min(c.screen.X-pad*2, c.width(label)+pad*2+c.u(44))
	h := c.u(38)
	x, y := max(pad, c.screen.X*12/1000), max(pad, c.screen.Y*82/1000)
	points := []image.Point{image.Pt(x, y)}
	if len(avoid) > 0 {
		points = append(points, image.Pt(avoid[0].Min.X, avoid[0].Max.Y+pad))
	}
	points = append(points, image.Pt(c.screen.X-w-x, y), image.Pt(x, c.screen.Y-h-y), image.Pt(c.screen.X-w-x, c.screen.Y-h-y))
	r := place(c.screen, image.Pt(w, h), points, avoid, pad)
	c.box(r, c.u(10), 0x536a80)
	c.box(r.Inset(1), c.u(9), ink)
	badge := image.Rect(r.Min.X+pad, r.Min.Y+c.u(7), r.Min.X+pad+c.u(34), r.Max.Y-c.u(7))
	c.box(badge, c.u(6), accent)
	c.text(badge, ink, c.badge, win.DT_CENTER)
	c.text(image.Rect(badge.Max.X+c.u(10), r.Min.Y, r.Max.X-pad, r.Max.Y), paper, label, 0)
	return r
}
