package main

import (
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

type overlayFace struct {
	name   string
	weight int32
}

func (f overlayFace) create(height int32) win.HFONT {
	lf := win.LOGFONT{LfHeight: -height, LfWeight: f.weight, LfQuality: 5, LfCharSet: 1}
	copy(lf.LfFaceName[:], utf16.Encode([]rune(f.name)))
	return win.CreateFontIndirect(&lf)
}

type overlayTypography struct {
	title, regular, medium, bold, price overlayFace
}

func (f overlayTypography) text(weight int32) overlayFace {
	switch weight {
	case priceWeight:
		return f.price
	case 700:
		return f.bold
	case 600:
		return f.medium
	default:
		return f.regular
	}
}

var notoTC = overlayTypography{
	title:   overlayFace{"Noto Serif TC", 700},
	regular: overlayFace{"Noto Sans TC", 400},
	medium:  overlayFace{"Noto Sans TC Medium", 500},
	bold:    overlayFace{"Noto Sans TC", 700},
	price:   overlayFace{"Noto Sans TC Black", priceWeight},
}

var classicTC = overlayTypography{
	title:   overlayFace{"Microsoft JhengHei UI", 700},
	regular: overlayFace{"Microsoft JhengHei UI", 500},
	medium:  overlayFace{"Microsoft JhengHei UI", 600},
	bold:    overlayFace{"Microsoft JhengHei UI", 700},
	price:   overlayFace{"Segoe UI Black", priceWeight},
}

// CreateFontIndirect can succeed even when GDI silently substitutes a
// different family. Check the actual selection once, before drawing cards.
func (f overlayFace) available(dc win.HDC) bool {
	font := f.create(24)
	if font == 0 {
		return false
	}
	defer win.DeleteObject(win.HGDIOBJ(font))
	old := win.SelectObject(dc, win.HGDIOBJ(font))
	if old == 0 {
		return false
	}
	defer win.SelectObject(dc, old)
	var name [win.LF_FACESIZE]uint16
	n, _, _ := gdi.NewProc("GetTextFaceW").Call(uintptr(dc), uintptr(len(name)), uintptr(unsafe.Pointer(&name[0])))
	return n > 0 && strings.EqualFold(windows.UTF16ToString(name[:]), f.name)
}

func selectOverlayFonts(available func(overlayFace) bool) overlayTypography {
	for _, face := range []overlayFace{notoTC.title, notoTC.regular, notoTC.medium, notoTC.bold, notoTC.price} {
		if !available(face) {
			return classicTC
		}
	}
	return notoTC
}

var overlayFonts = sync.OnceValue(func() overlayTypography {
	dc := win.CreateCompatibleDC(0)
	if dc == 0 {
		return classicTC
	}
	defer win.DeleteDC(dc)
	return selectOverlayFonts(func(face overlayFace) bool { return face.available(dc) })
})
