package main

import (
	"fmt"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

var (
	user       = windows.NewLazySystemDLL("user32.dll")
	gdi        = windows.NewLazySystemDLL("gdi32.dll")
	fillRect   = user.NewProc("FillRect")
	brush      = gdi.NewProc("CreateSolidBrush")
	setLayered = user.NewProc("SetLayeredWindowAttributes")
)

func ptr(s string) *uint16          { p, _ := syscall.UTF16PtrFromString(s); return p }
func color(rgb uint32) win.COLORREF { return win.COLORREF(rgb>>16 | rgb&0xff00 | (rgb&0xff)<<16) }

type canvas struct {
	dc  win.HDC
	pct int32
}

func (c canvas) u(n int32) int32 { return (c.pct*n + 50) / 100 }
func (c canvas) box(x, y, w, h int32, rgb uint32) {
	if w <= 0 || h <= 0 {
		return
	}
	rect := win.RECT{Left: c.u(x), Top: c.u(y), Right: c.u(x + w), Bottom: c.u(y + h)}
	b, _, _ := brush.Call(uintptr(color(rgb)))
	if b != 0 {
		fillRect.Call(uintptr(c.dc), uintptr(unsafe.Pointer(&rect)), b)
		win.DeleteObject(win.HGDIOBJ(b))
	}
}
func (c canvas) text(x, y, w, h, height, weight int32, rgb uint32, s string, align uint32) {
	if s == "" {
		return
	}
	lf := win.LOGFONT{LfHeight: -c.u(height), LfWeight: weight, LfQuality: 5, LfCharSet: 1}
	copy(lf.LfFaceName[:], utf16.Encode([]rune("Microsoft JhengHei UI")))
	font := win.CreateFontIndirect(&lf)
	if font == 0 {
		return
	}
	old := win.SelectObject(c.dc, win.HGDIOBJ(font))
	defer func() { win.SelectObject(c.dc, old); win.DeleteObject(win.HGDIOBJ(font)) }()
	var measure win.SIZE
	if height >= 17 && win.GetTextExtentPoint32(c.dc, ptr(s), int32(len(utf16.Encode([]rune(s)))), &measure) && measure.CX > c.u(w) {
		smaller := max(int32(16), min(height-1, height*c.u(w)/measure.CX))
		c.text(x, y, w, h, smaller, weight, rgb, s, align)
		return
	}
	win.SetBkMode(c.dc, 1)
	rect := win.RECT{Left: c.u(x), Top: c.u(y), Right: c.u(x + w), Bottom: c.u(y + h)}
	style := uint32(win.DT_SINGLELINE | win.DT_VCENTER | win.DT_NOPREFIX | win.DT_END_ELLIPSIS)
	style |= align
	win.SetTextColor(c.dc, color(rgb))
	win.DrawTextEx(c.dc, ptr(s), -1, &rect, style, nil)
}

const panelW = 720
const panelH = 226
const textLeft = 26
const textRight = panelW - textLeft
const lineW = textRight - textLeft

func dimensions(s Session) (int32, int32) {
	if s.Card.Compact {
		return 530, 50
	}
	if s.Card.Reference != "" {
		return panelW, panelH + 32
	}
	return panelW, panelH
}

type palette struct {
	title, header, trim uint32
}

func itemPalette(rarity string) palette {
	switch rarity {
	case "unique":
		return palette{0xffa361, 0x271a14, 0xa2653e}
	case "rare":
		return palette{0xffea85, 0x211f15, 0x948450}
	case "magic":
		return palette{0xacc4ff, 0x191c25, 0x69789d}
	case "normal":
		return palette{0xe4e4e4, 0x1d1d1d, 0x777776}
	case "gem":
		return palette{0x97e5d5, 0x10201f, 0x467f78}
	}
	return palette{0xe9d7b0, 0x211f1b, 0x8e805f}
}

// Keep the rarity tint inside the name strip. Leave the entire text field
// below it flat, so even a short price is legible over combat effects.
func (c canvas) background(s Session, p palette) {
	width, height := dimensions(s)
	c.box(0, 0, width, height, 0x060607)
	c.box(0, 0, width, 50, p.header)
	c.box(0, 0, width, 1, p.trim)
	c.box(0, 49, width, 1, p.trim)
	c.box(0, 0, 1, 50, p.trim)
	c.box(width-1, 0, 1, 50, p.trim)
	for i := int32(0); i < 11; i++ {
		x := i + 3
		for _, pos := range []int32{x, width - x - 1} {
			c.box(pos, 13-i, 1, 1, p.trim)
			c.box(pos, 36+i, 1, 1, p.trim)
		}
	}
	if !s.Card.Compact {
		c.box(textLeft, height-47, lineW, 1, 0x393938)
	}
}

func (c canvas) draw(s Session, now time.Time) {
	const (
		ivory = 0xfff3da
		muted = 0xbcbcb9
		blue  = 0xbac3f5
		gold  = 0xdec69e
	)
	card := s.Card
	width, h := dimensions(s)
	p := itemPalette(s.Rarity)
	c.background(s, p)
	if card.Compact {
		c.text(textLeft, 1, 77, 48, 20, 700, gold, card.Shortcut, win.DT_LEFT)
		c.box(111, 15, 1, 20, 0x5a544b)
		c.text(129, 1, width-129-textLeft, 48, 22, 700, ivory, card.Price, win.DT_LEFT)
		return
	}
	c.text(textLeft, 0, lineW, 50, 28, 700, p.title, card.Title, win.DT_LEFT)
	c.text(textLeft, 55, lineW, 30, 19, 500, 0xc5bcae, card.Source, win.DT_LEFT)
	mainColor := uint32(ivory)
	if card.Notice {
		mainColor = 0xffcfb3
	}
	if first, second, ok := strings.Cut(card.Price, "\n"); ok {
		c.text(textLeft, 83, lineW, 29, 24, 700, mainColor, first, win.DT_LEFT)
		c.text(textLeft, 112, lineW, 29, 24, 700, mainColor, second, win.DT_LEFT)
	} else {
		c.text(textLeft, 82, lineW, 57, 40, 700, mainColor, card.Price, win.DT_LEFT)
	}
	c.text(textLeft, 137, lineW, 34, 22, 600, blue, card.Detail, win.DT_LEFT)
	c.text(textLeft, 169, lineW, 34, 20, 500, gold, card.Reference, win.DT_LEFT)
	c.text(textLeft, h-45, lineW-88, 43, 18, 500, muted, card.Note, win.DT_LEFT)
	if !s.Loading {
		duration := max(time.Duration(0), s.Until.Sub(now))
		c.text(textRight-80, h-45, 80, 43, 18, 600, muted, fmt.Sprintf("%d 秒", (duration+time.Second-1)/time.Second), win.DT_RIGHT)
	}
}

func (a *app) paint() {
	var ps win.PAINTSTRUCT
	dc := win.BeginPaint(a.h, &ps)
	defer win.EndPaint(a.h, &ps)
	if !a.state.Active || dc == 0 {
		return
	}
	c := canvas{pct: a.scale}
	pw, ph := dimensions(a.state)
	w, h := c.u(pw), c.u(ph)
	c.dc = win.CreateCompatibleDC(dc)
	if c.dc == 0 {
		return
	}
	defer win.DeleteDC(c.dc)
	bm := win.CreateCompatibleBitmap(dc, w, h)
	if bm == 0 {
		return
	}
	old := win.SelectObject(c.dc, win.HGDIOBJ(bm))
	c.draw(a.state, time.Now())
	win.BitBlt(dc, 0, 0, w, h, c.dc, 0, 0, win.SRCCOPY)
	win.SelectObject(c.dc, old)
	win.DeleteObject(win.HGDIOBJ(bm))
}

func (a *app) position() {
	var r win.RECT
	h := win.HWND(a.state.Window)
	if !win.GetClientRect(h, &r) || r.Right < 400 || r.Bottom < 250 {
		a.hide("bounds")
		return
	}
	pt := win.POINT{}
	if !win.ClientToScreen(h, &pt) {
		a.hide("bounds")
		return
	}
	a.scale = min(max(int32(78), r.Bottom*100/1296), int32(165), r.Right*96/panelW)
	c := canvas{pct: a.scale}
	pw, ph := dimensions(a.state)
	w, height := c.u(pw), c.u(ph)
	x := pt.X + (r.Right-w)/2
	y := pt.Y + r.Bottom - height - c.u(72)
	if a.state.Card.Compact {
		y = pt.Y + r.Bottom - height - c.u(8)
	}
	if win.GetForegroundWindow() != h {
		a.hide("focus")
		return
	}
	if !win.SetWindowPos(a.h, win.HWND_TOPMOST, x, y, w, height, win.SWP_NOACTIVATE|win.SWP_SHOWWINDOW|win.SWP_NOOWNERZORDER) {
		a.hide("position")
		return
	}
	a.redraw()
}
func (a *app) redraw() {
	win.InvalidateRect(a.h, nil, false)
	win.UpdateWindow(a.h)
}
