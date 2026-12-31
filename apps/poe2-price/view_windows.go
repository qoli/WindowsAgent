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
	c.drawText(x, y, w, h, height, overlayFonts().text(weight), rgb, s, align)
}

func (c canvas) drawText(x, y, w, h, height int32, face overlayFace, rgb uint32, s string, align uint32) {
	if s == "" {
		return
	}
	font := face.create(c.u(height))
	if font == 0 {
		return
	}
	old := win.SelectObject(c.dc, win.HGDIOBJ(font))
	defer func() { win.SelectObject(c.dc, old); win.DeleteObject(win.HGDIOBJ(font)) }()
	var measure win.SIZE
	if height >= 17 && win.GetTextExtentPoint32(c.dc, ptr(s), int32(len(utf16.Encode([]rune(s)))), &measure) && measure.CX > c.u(w) {
		smaller := max(int32(16), min(height-1, height*c.u(w)/measure.CX))
		c.drawText(x, y, w, h, smaller, face, rgb, s, align)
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
const priceWeight = 900
const textLeft = 26
const textRight = panelW - textLeft
const lineW = textRight - textLeft
const firstRow = 58
const footerH = 48
const notificationGap = 7

func frontDimensions(s Session) (int32, int32) {
	if s.Card.Compact {
		if len(s.summaries()) > 0 {
			return panelW, 50
		}
		return 530, 50
	}
	height := int32(firstRow + footerH)
	if w := s.Card.way; w != nil {
		height += w.height()
	}
	if s.Card.way == nil || !s.Card.way.primary {
		if v := s.Card.appraisal; v != nil && len(v.Rounds) > 0 {
			for _, r := range v.displayRows() {
				height += r.layout(r.RequestID == v.SelectedRequestID || r.RequestID == v.ComparisonOnlyID).height()
			}
		} else {
			height += singleLayout(s.Card).height()
		}
	}
	if s.Card.Reference != "" {
		height += 34
	}
	return panelW, height
}

func dimensions(s Session) (int32, int32) {
	width, height := frontDimensions(s)
	for _, n := range s.summaries() {
		height += notificationGap + summaryLayout(n.card).height()
	}
	return width, height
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
	width, height := frontDimensions(s)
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
	width, y := frontDimensions(s)
	c.drawFront(s, now)
	for _, n := range s.summaries() {
		c.box(0, y, width, notificationGap, 0)
		y += notificationGap
		q := summaryLayout(n.card)
		c.drawSummary(y, n, q, now)
		y += q.height()
	}
}

func (c canvas) drawFront(s Session, now time.Time) {
	const (
		ivory = 0xfff3da
		muted = 0xbcbcb9
		gold  = 0xdec69e
	)
	card := s.Card
	width, h := frontDimensions(s)
	p := itemPalette(s.Rarity)
	c.background(s, p)
	if card.Compact {
		c.text(textLeft, 1, 77, 48, 20, 700, gold, card.Shortcut, win.DT_LEFT)
		c.box(111, 15, 1, 20, 0x5a544b)
		c.text(129, 1, width-129-textLeft, 48, 22, 700, ivory, card.Price, win.DT_RIGHT)
		return
	}
	if card.way != nil && card.way.primary {
		c.heading(card.Title, card.Source, p)
	} else if card.appraisal != nil && len(card.appraisal.Rounds) > 0 {
		c.heading(card.Title, card.Source, p)
		c.drawAppraisal(card)
	} else {
		single := singleLayout(card)
		c.heading(card.Title, single.method, p)
		c.drawSingle(card, single)
	}
	bottom := h - footerH
	if card.Reference != "" {
		bottom -= 34
		c.drawReference(card.Reference, bottom)
	}
	if w := card.way; w != nil {
		c.drawWay(w, bottom-w.height())
	}
	c.text(textLeft, h-45, lineW-88, 43, 18, 500, muted, card.Note, win.DT_LEFT)
	if !s.Loading {
		c.text(textRight-80, h-45, 80, 43, 18, 600, muted, fmt.Sprintf("%d 秒", secondsLeft(s.Until, now)), win.DT_RIGHT)
	}
}

// The two previous notifications retain the selected quote, not the price
// of the last (often broadest) comparison. Keep warnings and source visible.
type summaryQuote struct {
	caption string
	prices  []string
}

func summaryLayout(card Card) summaryQuote {
	source, _, _ := strings.Cut(card.Source, "   ·   ")
	label, detail := strings.TrimSpace(source), card.Detail
	switch {
	case card.way != nil && card.way.primary:
		detail = card.Detail
	case card.way != nil && card.way.diverged:
		detail = "需複核  ·  POE2WAY " + card.way.price()
	case card.CachedFrom != "":
		detail = "更新未完成"
	case card.appraisal != nil && card.appraisal.ComparisonOnlyID != "":
		detail = card.Note
	case card.Notice && card.Reference != "":
		detail = card.Reference
	case card.appraisal != nil && card.appraisal.SelectedRequestID != "":
		for _, r := range card.appraisal.Rounds {
			if r.RequestID == card.appraisal.SelectedRequestID {
				detail = r.Change + "  ·  " + r.Detail
				if r.needsReview() {
					label += "  ·  封頂差距大，需複核"
				}
				if len(r.Versions) > 1 {
					label += "  ·  分幣掛價"
				} else if r.Comparable < 5 {
					label += "  ·  樣本少"
				} else if len(r.Uncapped) > 0 {
					label += "  ·  較優掛價封頂"
				} else if r.Strategy == buyerStrategy && r.LowD == 0 {
					label += "  ·  缺匯率"
				}
				break
			}
		}
	case strings.HasPrefix(card.Reference, "估值約 "):
		_, detail = referenceParts(card.Reference)
	case strings.Contains(card.Note, "樣本不全"):
		label += "  ·  樣本不全"
	}
	if detail != "" {
		label += "  ·  " + detail
	}
	q := summaryQuote{caption: label}
	for _, line := range strings.Split(card.Price, "\n") {
		// Break long lists between offers, keeping their original currencies.
		line = strings.ReplaceAll(line, "   ·   ", "、")
		if strings.Contains(line, "、") {
			q.prices = append(q.prices, wrapCaption(line, 28)...)
		} else {
			q.prices = append(q.prices, line)
		}
	}
	return q
}

func (q summaryQuote) height() int32 { return 78 + 32*int32(len(q.prices)-1) }

func (c canvas) drawSummary(y int32, n notification, q summaryQuote, now time.Time) {
	p := itemPalette(n.rarity)
	h := q.height()
	c.box(0, y, panelW, h, 0x0b0b0c)
	c.box(0, y, panelW, 1, p.trim)
	const priceLeft = 342
	c.drawText(textLeft, y+2, priceLeft-textLeft-12, 42, 24, overlayFonts().title, p.title, n.card.Title, win.DT_LEFT)
	size, weight, ink := int32(32), int32(priceWeight), uint32(0xfff3da)
	if n.card.Notice && (n.card.way == nil || !n.card.way.primary && !n.card.way.diverged) {
		size, weight, ink = 22, 700, 0xffcfb3
	} else if len(q.prices) > 1 {
		size = 25
	}
	for i, line := range q.prices {
		c.text(priceLeft, y+4+32*int32(i), textRight-priceLeft, 38, size, weight, ink, priceLine(line), win.DT_RIGHT)
	}
	c.text(textLeft, y+h-36, lineW-88, 31, 18, 500, 0xc5bcae, q.caption, win.DT_LEFT)
	c.text(textRight-80, y+h-36, 80, 31, 18, 600, 0xbcbcb9, fmt.Sprintf("%d 秒", secondsLeft(n.until, now)), win.DT_RIGHT)
}

// Keep the same two outer edges for the title, prices, timestamps and timer.
// Reserve less of the name strip for a short capture method.
func (c canvas) heading(title, source string, p palette) {
	var w int32
	if source != "" {
		w = min(284, int32(len([]rune(source)))*19+4)
		c.text(textRight-w, 0, w, 50, 18, 500, 0xd8cebb, source, win.DT_RIGHT)
		w += 18
	}
	c.drawText(textLeft, 0, lineW-w, 50, 28, overlayFonts().title, p.title, title, win.DT_LEFT)
}

type singleQuote struct {
	source, method               string
	lines                        []string
	lineHeight, fontSize, weight int32
}

func singleLayout(card Card) singleQuote {
	source, method, _ := strings.Cut(card.Source, "   ·   ")
	q := singleQuote{source: strings.TrimSpace(source), method: strings.TrimSpace(method),
		lines: strings.Split(card.Price, "\n"), lineHeight: 60, fontSize: 46, weight: priceWeight}
	if card.Notice && (card.way == nil || !card.way.diverged) || card.appraisal != nil || !strings.ContainsAny(card.Price, "0123456789") {
		q.fontSize, q.lineHeight, q.weight = 30, 48, 700
	} else if len(q.lines) > 1 {
		q.fontSize, q.lineHeight = 32, 43
	}
	return q
}

func (q singleQuote) height() int32 { return int32(len(q.lines))*q.lineHeight + 40 }

// A black en dash can touch both adjacent figures at small sizes. Only
// change the on-screen string; the original range is stored verbatim.
func priceLine(s string) string {
	return strings.ReplaceAll(strings.TrimSuffix(s, "、"), "–", "\u2009–\u2009")
}

func (c canvas) drawSingle(card Card, q singleQuote) {
	priceColor := uint32(0xfff3da)
	if card.Notice {
		priceColor = 0xffcfb3
	}
	// Allow the source and amount to share a line without either running
	// through the other. The following detail line has the entire width.
	w := min(int32(280), int32(len([]rune(q.source)))*21+4)
	c.text(textLeft, firstRow, w, q.lineHeight, 21, 700, 0xdec69e, q.source, win.DT_LEFT)
	y := int32(firstRow)
	for _, line := range q.lines {
		c.text(textLeft+w+14, y, lineW-w-14, q.lineHeight, q.fontSize, q.weight, priceColor, priceLine(line), win.DT_RIGHT)
		y += q.lineHeight
	}
	c.text(textLeft, y, lineW, 32, 22, 600, 0xbac3f5, card.Detail, win.DT_LEFT)
}

func referenceParts(reference string) (string, string) {
	const separator = "  ·  "
	split := strings.LastIndex(reference, separator)
	if split < 0 {
		return reference, ""
	}
	left, right := strings.TrimSpace(reference[:split]), strings.TrimSpace(reference[split+len(separator):])
	// The exchange and the older Radar format both put the amount first.
	if strings.HasPrefix(left, "估值約 ") {
		return right, left
	}
	if amount, ok := strings.CutPrefix(left, "Radar   "); ok {
		return "Radar" + separator + right, amount
	}
	return left, right
}

func (c canvas) drawReference(reference string, y int32) {
	left, right := referenceParts(reference)
	if right == "" {
		c.text(textLeft, y, lineW, 30, 20, 600, 0xdec69e, left, win.DT_LEFT)
		return
	}
	w := min(int32(330), int32(len([]rune(left)))*19+6)
	c.text(textLeft, y, w, 30, 18, 500, 0xc5bcae, left, win.DT_LEFT)
	c.text(textLeft+w+12, y, lineW-w-12, 30, 22, 700, 0xdec69e, priceLine(right), win.DT_RIGHT)
}

func (c canvas) drawWay(w *wayDisplay, y int32) {
	if !w.primary {
		c.box(textLeft, y, lineW, 1, 0x393938)
		line := "POE2WAY 參考"
		if len(w.lines) > 1 {
			line += "  ·  " + w.caption
		}
		c.text(textLeft, y+2, lineW, 28, 18, 600, 0xdec69e, line, win.DT_LEFT)
		y += 30
	}
	for i, row := range w.lines {
		left, lines := row.layout()
		h := row.height()
		color, size := uint32(0xfff3da), int32(34)
		if !w.primary || len(w.lines) > 1 && i == len(w.lines)-1 {
			color, size = 0xdec69e, 27
		}
		if w.diverged {
			color, size = 0xffcfb3, 32
		}
		c.text(left, y, textRight-left, h-4, size, priceWeight, color, priceLine(row.price), win.DT_RIGHT)
		for j, line := range lines {
			c.text(textLeft, y+int32(j)*25, left-textLeft-14, 26, 20, 600, 0xbac3f5, line, win.DT_LEFT)
		}
		c.text(textLeft, y+h-28, left-textLeft-14, 24, 17, 500, 0xbcbcb9, row.stamp, win.DT_LEFT)
		y += h
	}
}

func (c canvas) drawAppraisal(card Card) {
	const captionLeft, priceLeft = 121, 352
	v := card.appraisal
	y := int32(firstRow)
	for i, r := range v.displayRows() {
		row := r.layout(r.RequestID == v.SelectedRequestID || r.RequestID == v.ComparisonOnlyID)
		if i > 0 {
			c.box(textLeft, y-5, lineW, 1, 0x302f2e)
		}
		label := fmt.Sprintf("第 %d 組", r.Attempt)
		labelColor, priceColor := uint32(0xc5bcae), uint32(0xe7e4de)
		weight := int32(priceWeight)
		if r.RequestID == v.SelectedRequestID {
			label = "主參考"
			labelColor, priceColor = 0xf5d49c, 0xfff3da
		} else if r.RequestID == v.ComparisonOnlyID {
			label = v.comparisonLabel(r)
			labelColor = 0xdec69e
		} else if !row.quoted {
			priceColor = 0xc6c3bd
			weight = 500
		}
		c.text(textLeft, y, captionLeft-textLeft-8, row.priceHeight, 20, 700, labelColor, label, win.DT_LEFT)
		yy := y
		for j, price := range row.prices {
			captionColor := uint32(0xd3cdc5)
			if strings.Contains(row.captions[j], "價差大") {
				captionColor = 0xffbc83
			}
			c.text(captionLeft, yy, priceLeft-captionLeft-10, row.priceHeight, 18, 500, captionColor, row.captions[j], win.DT_LEFT)
			c.text(priceLeft, yy, textRight-priceLeft, row.priceHeight, row.priceSize, weight, priceColor, priceLine(price), win.DT_RIGHT)
			yy += row.priceHeight
		}
		stampLeft := textRight - row.stampWidth
		c.text(stampLeft, yy, row.stampWidth, 27, 17, 500, 0xbcbcb9, r.sampledTime(), win.DT_RIGHT)
		for _, detail := range row.conditions {
			c.text(textLeft, yy, stampLeft-textLeft-10, 27, 20, 500, 0xbac3f5, detail, win.DT_LEFT)
			yy += 27
		}
		for j, evidence := range row.impact {
			// Evidence has its own sample and scale, separate from the
			// official currency and match counts in the price row.
			if j == 0 {
				c.text(textLeft, yy, 101, 27, 18, 600, 0xd4bb8a, "POE2WAY", win.DT_LEFT)
			}
			c.text(134, yy, 326, 27, 18, 500, 0xdcd6ca, evidence.Label, win.DT_LEFT)
			c.text(466, yy, 85, 27, 17, 500, 0xbcbcb9, evidence.Sample, win.DT_RIGHT)
			c.text(557, yy, textRight-557, 27, 18, 700, 0xe3c994, evidence.Effect, win.DT_RIGHT)
			yy += 27
		}
		y += row.height()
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
	pw, ph := dimensions(a.state)
	a.scale = min(max(int32(78), r.Bottom*100/1296), int32(165), r.Right*96/panelW, r.Bottom*98/(ph+72))
	c := canvas{pct: a.scale}
	w, height := c.u(pw), c.u(ph)
	x := pt.X + (r.Right-w)/2
	y := pt.Y + r.Bottom - height - c.u(72)
	if a.state.Card.Compact && len(a.state.summaries()) == 0 {
		y = pt.Y + r.Bottom - height - c.u(8)
	}
	var pid uint32
	win.GetWindowThreadProcessId(h, &pid)
	if win.GetForegroundWindow() != h || pid != a.state.PID {
		a.hide("focus")
		return
	}
	if !win.SetWindowPos(a.h, win.HWND_TOPMOST, x, y, w, height, win.SWP_NOACTIVATE|win.SWP_SHOWWINDOW|win.SWP_NOOWNERZORDER) {
		a.hide("position")
		return
	}
	a.lastRedraw = a.state.countdowns(time.Now())
	a.redraw()
}
func (a *app) redraw() {
	win.InvalidateRect(a.h, nil, false)
	win.UpdateWindow(a.h)
}
