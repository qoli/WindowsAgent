//go:build windows && amd64

package screenosd

import (
	"flag"
	"image"
	"image/color"
	"image/png"
	"os"
	"runtime"
	"testing"
	"unsafe"

	"github.com/lxn/win"
	"github.com/qoli/WindowsAgent/internal/osdxml"
	"golang.org/x/sys/windows"
)

var preview = flag.Bool("intent.preview", false, "save synthetic layout beside the test binary")

func TestRenderLayout(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	screen := image.Pt(1920, 1080)
	dc := win.CreateCompatibleDC(0)
	if dc == 0 {
		t.Fatal("no DC")
	}
	defer win.DeleteDC(dc)
	bmi := win.BITMAPINFOHEADER{BiWidth: int32(screen.X), BiHeight: -int32(screen.Y), BiPlanes: 1, BiBitCount: 32, BiCompression: win.BI_RGB}
	bmi.BiSize = uint32(unsafe.Sizeof(bmi))
	var pixels unsafe.Pointer
	bmp := win.CreateDIBSection(dc, &bmi, win.DIB_RGB_COLORS, &pixels, 0, 0)
	if bmp == 0 || pixels == nil {
		t.Fatal("no DIB")
	}
	defer win.DeleteObject(win.HGDIOBJ(bmp))
	old := win.SelectObject(dc, win.HGDIOBJ(bmp))
	defer win.SelectObject(dc, old)
	c := canvas{dc: dc, screen: screen, badge: "F9"}
	a := osdxml.Layout{}
	a.Summary = "先保留目前的裝備。換上新戒指雖然能多拿 12% 攻速，但要先補足 28% 冰冷抗性，否則生存會受影響。"
	a.Position = []int{420, 110}
	a.Tags = []osdxml.Tag{{Label: "冰冷抗性", Box: []int{80, 300, 240, 335}}, {Label: "攻擊速度", Box: []int{80, 345, 225, 380}}, {Label: "比較這件", Arrow: true, Box: []int{745, 545, 852, 680}}}
	card := c.draw(Layer{Layout: a, Marks: []bool{true, true, true}, ListUnverified: true})
	if c.failed || card.Min != image.Pt(806, 118) || win.GetPixel(dc, 0, 0) != colorRef(keyColor) || win.GetPixel(dc, int32(card.Min.X+10), int32(card.Min.Y+25)) != colorRef(ink) {
		t.Fatalf("render failed=%v card=%v key=%v ink=%v", c.failed, card, win.GetPixel(dc, 0, 0), win.GetPixel(dc, int32(card.Min.X+10), int32(card.Min.Y+25)))
	}
	for i, tg := range a.Tags {
		if tg.Arrow {
			a, b := tg.Points(screen)
			pt := a.Add(b).Div(2)
			if win.GetPixel(dc, int32(pt.X), int32(pt.Y)) != colorRef(0xb9adff) || win.GetPixel(dc, int32(b.X), int32(b.Y)) != colorRef(keyColor) {
				t.Fatal("missing arrow or covered tip")
			}
			continue
		}
		box := tg.Rect(screen)
		if win.GetPixel(dc, int32(box.Min.X+5), int32(box.Min.Y-1)) == colorRef(keyColor) || win.GetPixel(dc, int32(box.Min.X+5), int32(box.Min.Y+3)) != colorRef(keyColor) {
			t.Fatalf("target %d has no hollow outline", i)
		}
	}
	strip := c.queueStrip("等待 3 批 · 5 張    回答中 1    長按 F9 取消等待", []image.Rectangle{card})
	if strip.Overlaps(card) || c.failed {
		t.Fatal("queue strip obscures card")
	}
	if *preview {
		// This is a memory bitmap of fixture strings. It never reads the desktop.
		windows.NewLazySystemDLL("gdi32.dll").NewProc("GdiFlush").Call()
		bgra := unsafe.Slice((*byte)(pixels), screen.X*screen.Y*4)
		out := image.NewRGBA(image.Rectangle{Max: screen})
		for i := 0; i < len(bgra); i += 4 {
			v := color.RGBA{R: bgra[i+2], G: bgra[i+1], B: bgra[i], A: 255}
			if v.R == 255 && v.G == 0 && v.B == 255 {
				v = color.RGBA{R: 54, G: 62, B: 75, A: 255}
			}
			out.SetRGBA(i/4%screen.X, i/4/screen.X, v)
		}
		exe, err := os.Executable()
		check(t, err)
		f, err := os.OpenFile(exe+".png", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		check(t, err)
		check(t, png.Encode(f, out))
		check(t, f.Close())
	}
	partial := c.draw(Layer{Layout: a, Marks: []bool{true, false, false}, ListUnverified: true})
	if c.failed || partial.Dy() <= card.Dy() {
		t.Fatal("missing caption for unverified targets")
	}
	r := a.Tags[1].Rect(screen)
	if win.GetPixel(dc, int32(r.Min.X+5), int32(r.Min.Y-1)) != colorRef(keyColor) {
		t.Fatal("unverified outline remained")
	}
	from, to := a.Tags[2].Points(screen)
	mid := from.Add(to).Div(2)
	if win.GetPixel(dc, int32(mid.X), int32(mid.Y)) != colorRef(keyColor) {
		t.Fatal("unverified arrow remained")
	}
	c.draw(Layer{Layout: a, Note: "標記已隱藏"})
	if c.failed || win.GetPixel(dc, 170, 323) != colorRef(keyColor) {
		t.Fatal("mark remained after dismissal")
	}
}
