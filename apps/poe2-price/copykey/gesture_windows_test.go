package main

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"github.com/qoli/WindowsAgent/apps/poe2-price/internal/f8gate"
	"github.com/qoli/WindowsAgent/internal/foreground"
)

// Route messages only to this test's private, invisible window. The test
// never registers a hotkey, reads the clipboard or invokes a copy chord.
func TestGestureDelivery(t *testing.T) {
	if os.Getenv("POE2_PRICE_GESTURE_QA") != "1" {
		t.Skip("requires an interactive Windows desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	game := win.GetForegroundWindow()
	id, err := foreground.Snapshot()
	if err != nil || game == 0 {
		t.Fatal("no stable foreground")
	}
	old := overlay
	overlay = ptr(fmt.Sprintf("PriceGestureTest-%d-%d", os.Getpid(), time.Now().UnixNano()))
	defer func() { overlay = old }()
	inst := win.GetModuleHandle(nil)
	mode := f8gate.Ready
	wc := win.WNDCLASSEX{HInstance: inst, LpszClassName: overlay, LpfnWndProc: syscall.NewCallback(func(h win.HWND, m uint32, w, l uintptr) uintptr {
		if m == msgCheckMode {
			return uintptr(mode)
		}
		return win.DefWindowProc(h, m, w, l)
	})}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if win.RegisterClassEx(&wc) == 0 {
		t.Fatal("class registration")
	}
	defer user.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(overlay)), uintptr(inst))
	h := win.CreateWindowEx(win.WS_EX_NOACTIVATE|win.WS_EX_TOOLWINDOW, overlay, nil, win.WS_POPUP, 0, 0, 0, 0, 0, 0, inst, nil)
	if h == 0 || win.FindWindow(overlay, nil) != h {
		t.Fatal("private window")
	}
	defer win.DestroyWindow(h)
	r := relay{window: h, game: game, identity: id, direct: true}
	if !r.focused() {
		t.Fatal("unexpected foreground")
	}
	start := time.Now()
	verify := func(g gesture, want uint32) {
		t.Helper()
		if g != hold && g != doubleTap && !(g == singleTap && r.memory) {
			t.Fatal("unexpected dispatch", g)
		}
		r.dispatch(g)
		var m win.MSG
		take := func() bool { return win.PeekMessage(&m, h, msgCopyStart, msgMemory, win.PM_REMOVE) }
		if want != 0 && (!take() || m.Message != want || m.WParam != uintptr(h) || m.LParam != uintptr(id.ProcessID)) {
			t.Fatalf("unexpected message %+v, want %d", m, want)
		}
		if take() || r.press.pending() || r.gestureView != 0 || r.serial != 0 {
			t.Fatal("extra action or pending press")
		}
	}
	for _, enabled := range []bool{true, false} {
		r.direct, r.gestureView = enabled, h
		r.press.press(start)
		r.press.sample(start.Add(25*time.Millisecond), false)
		r.press.press(start.Add(115 * time.Millisecond))
		var want uint32
		if enabled {
			want = msgDirectOCR
		}
		verify(r.press.sample(start.Add(170*time.Millisecond), false), want)
	}
	// Only exercise single-tap dispatch with the relay's input path disabled.
	r.direct, r.memory = true, true
	for _, gate := range []f8gate.Mode{f8gate.MemoryReady, f8gate.Ready, f8gate.Paused, f8gate.Scanning, f8gate.Unavailable} {
		mode = gate
		r.gestureView = h
		r.press.press(start)
		r.press.sample(start.Add(time.Millisecond), false)
		var single, double uint32
		if gate == f8gate.MemoryReady {
			single, double = msgMemory, msgDirectOCR
		}
		verify(r.press.sample(start.Add(doubleWindow+20*time.Millisecond), false), single)
		r.gestureView = h
		r.press.press(start)
		r.press.press(start.Add(60 * time.Millisecond))
		verify(r.press.sample(start.Add(115*time.Millisecond), false), double)
		if !r.until.IsZero() {
			t.Fatal("armed a copy timeout")
		}
	}
	mode = f8gate.Paused
	if got := r.mode(h); got != f8gate.Paused || !got.CanStartPress() {
		t.Fatal("pause blocked the resume gesture", got)
	}
	r.direct, r.gestureView = true, h
	r.press.press(start)
	r.press.sample(start.Add(30*time.Millisecond), false)
	r.press.press(start.Add(100 * time.Millisecond))
	verify(r.press.sample(start.Add(160*time.Millisecond), false), 0)
	r.gestureView, r.until = h, start.Add(time.Second)
	r.press.press(start)
	verify(r.press.sample(start.Add(holdThreshold), true), msgHold)
	if !r.until.IsZero() || r.press.sample(start.Add(time.Second), false) != idle {
		t.Fatal("hold left a copy timeout or release action")
	}
	mode = f8gate.Scanning
	r.gestureView, r.until = h, start.Add(time.Second)
	r.press.press(start)
	r.wnd(h, msgScanStart, uintptr(h), 0)
	if r.press.pending() || r.gestureView != 0 || !r.until.IsZero() || r.mode(h).CanStartPress() {
		t.Fatal("active scan did not cancel gesture")
	}
	if win.IsWindowVisible(h) || !r.focused() {
		t.Fatal("desktop focus changed")
	}
}
