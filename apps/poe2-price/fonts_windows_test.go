package main

import (
	"runtime"
	"testing"

	"github.com/lxn/win"
)

func TestOverlayTypography(t *testing.T) {
	f := selectOverlayFonts(func(overlayFace) bool { return true })
	if f.title != (overlayFace{"Noto Serif TC", 700}) ||
		f.text(500) != (overlayFace{"Noto Sans TC", 400}) ||
		f.text(600) != (overlayFace{"Noto Sans TC Medium", 500}) ||
		f.text(700) != (overlayFace{"Noto Sans TC", 700}) ||
		f.text(priceWeight) != (overlayFace{"Noto Sans TC Black", 900}) {
		t.Fatalf("unexpected item, body or price font: %+v", f)
	}
	for _, missing := range []overlayFace{f.title, f.regular, f.medium, f.bold, f.price} {
		got := selectOverlayFonts(func(face overlayFace) bool { return face != missing })
		if got != classicTC {
			t.Fatalf("missing %+v left partial typography: %+v", missing, got)
		}
	}
}

func TestOverlayRejectsSubstitutedFont(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dc := win.CreateCompatibleDC(0)
	if dc == 0 {
		t.Fatal("memory DC")
	}
	defer win.DeleteDC(dc)
	if (overlayFace{"PoE2Price Missing Test Face", 700}).available(dc) {
		t.Fatal("GDI substituted an unrelated family")
	}
	t.Logf("selected fonts: %+v", overlayFonts())
}
