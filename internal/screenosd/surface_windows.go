//go:build windows && amd64

package screenosd

import (
	"fmt"
	"image"
	"runtime"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// PumpMessages runs on the window's locked OS thread. GetMessage may enter a
// Go window procedure for a sent message before writing the next posted one.
// The callback can move the Go stack, so USER32 needs a stable MSG address
// throughout the call, including reentrant dispatch.
func PumpMessages() error {
	var msg win.MSG
	var pin runtime.Pinner
	pin.Pin(&msg)
	defer pin.Unpin()
	for {
		result := win.GetMessage(&msg, 0, 0, 0)
		if result == 0 {
			return nil
		}
		if result < 0 {
			return fmt.Errorf("window message %d", result)
		}
		win.TranslateMessage(&msg)
		win.DispatchMessage(&msg)
	}
}

const (
	Styles             = win.WS_EX_LAYERED | win.WS_EX_NOACTIVATE | win.WS_EX_TRANSPARENT | win.WS_EX_TOOLWINDOW | win.WS_EX_TOPMOST
	excludeFromCapture = 0x11
)

var (
	user        = windows.NewLazySystemDLL("user32.dll")
	setLayered  = user.NewProc("SetLayeredWindowAttributes")
	setAffinity = user.NewProc("SetWindowDisplayAffinity")
	getAffinity = user.NewProc("GetWindowDisplayAffinity")
)

func ScreenSize() image.Point {
	return image.Pt(int(win.GetSystemMetrics(win.SM_CXSCREEN)), int(win.GetSystemMetrics(win.SM_CYSCREEN)))
}

func Excluded(h win.HWND) bool {
	var affinity uint32
	ok, _, _ := getAffinity.Call(uintptr(h), uintptr(unsafe.Pointer(&affinity)))
	return ok != 0 && affinity == excludeFromCapture
}

func DrawSurface(h win.HWND, screen image.Point, drawn *bool) string {
	if !win.IsWindowVisible(h) {
		// Alpha plus a transparent color key across the rest of the monitor.
		ok, _, _ := setLayered.Call(uintptr(h), uintptr(colorRef(keyColor)), 241, 3)
		aff, _, _ := setAffinity.Call(uintptr(h), excludeFromCapture)
		if ok == 0 || aff == 0 || !Excluded(h) || uint32(win.GetWindowLong(h, win.GWL_EXSTYLE))&Styles != Styles {
			return "display_protection"
		}
		if !win.SetWindowPos(h, win.HWND_TOPMOST, 0, 0, int32(screen.X), int32(screen.Y), win.SWP_NOACTIVATE|win.SWP_NOOWNERZORDER|win.SWP_SHOWWINDOW) {
			return "position_failed"
		}
	}
	*drawn = false
	win.InvalidateRect(h, nil, false)
	win.UpdateWindow(h)
	if !*drawn || !win.IsWindowVisible(h) || win.GetForegroundWindow() == h || !Excluded(h) {
		return "presentation_failed"
	}
	return ""
}
