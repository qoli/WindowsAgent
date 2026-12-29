//go:build windows && amd64

package intent

import (
	"flag"
	"image"
	"runtime"
	"testing"
	"time"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

var probe = flag.Bool("intent.probe", false, "inspect a currently displayed F9 answer without sending input")

func TestInactiveWindow(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h := win.CreateWindowEx(0, windows.StringToUTF16Ptr("STATIC"), nil, 0, 0, 0, 0, 0, win.HWND_MESSAGE, 0, win.GetModuleHandle(nil), nil)
	if h == 0 {
		t.Fatal("create message-only test window")
	}
	defer win.DestroyWindow(h)
	now := time.Now()
	i := inactiveWindow{window: h, pid: windows.GetCurrentProcessId(), until: now.Add(2 * time.Second)}
	if !i.matches(h, now) || i.matches(0, now) || i.matches(h+1, now) || i.matches(h, i.until) {
		t.Fatal("miss must apply only to this window before expiry")
	}
	i.pid++
	if i.matches(h, now) {
		t.Fatal("window owner changed")
	}
}

func TestTrayMenu(t *testing.T) {
	m, err := queueMenu(QueueStatus{Waiting: 1, Frames: 1}, []Batch{{Frames: []Frame{{Pressed: 123456789}}}}, remoteStatus{State: "idle"})
	if err != nil {
		t.Fatal(err)
	}
	win.DestroyMenu(m)
}

func TestInspectLiveOverlay(t *testing.T) {
	if !*probe {
		t.Skip("requires opt-in and a live F9 answer")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user.NewProc("SetThreadDpiAwarenessContext").Call(^uintptr(3))
	h := win.FindWindow(WindowClass(), nil)
	fg := win.GetForegroundWindow()
	var pid, fgPID uint32
	win.GetWindowThreadProcessId(fg, &fgPID)
	win.GetWindowThreadProcessId(h, &pid)
	var box win.RECT
	win.GetWindowRect(h, &box)
	styles := uint32(win.GetWindowLong(h, win.GWL_EXSTYLE))
	t.Logf("pid=%d foreground=%d visible=%v excluded=%v style=%08x rect=%+v", pid, fgPID, win.IsWindowVisible(h), excluded(h), styles, box)
	if h == 0 || fg == 0 || pid == fgPID || !win.IsWindowVisible(h) || !excluded(h) || styles&overlayStyles != overlayStyles || box.Left != 0 || box.Top != 0 || image.Pt(int(box.Right), int(box.Bottom)) != screenSize() {
		t.Fatal("overlay contract")
	}
}
