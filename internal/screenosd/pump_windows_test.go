//go:build windows && amd64

package screenosd

import (
	"fmt"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

//go:noinline
func growCallbackStack(depth int) byte {
	var scratch [4096]byte
	scratch[0] = byte(depth)
	if depth > 0 {
		scratch[1] = growCallbackStack(depth - 1)
	}
	runtime.KeepAlive(&scratch)
	return scratch[0] + scratch[1]
}

// SendMessage can invoke the Go window procedure while GetMessage is still
// waiting for a posted message. Force a stack relocation at that boundary.
func TestReentrantMessagePump(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const (
		nested = win.WM_APP + 61 + iota
		posted
		done
		depth = 96
	)
	var calls int
	var completed bool
	proc := syscall.NewCallback(func(h win.HWND, id uint32, w, l uintptr) uintptr {
		switch id {
		case nested:
			return uintptr(growCallbackStack(depth))
		case posted:
			if w == 7 && l == 9 {
				calls++
			}
		case done:
			completed = true
			win.PostQuitMessage(0)
		case win.WM_TIMER:
			win.PostQuitMessage(1)
		default:
			return win.DefWindowProc(h, id, w, l)
		}
		return 0
	})
	cls := windows.StringToUTF16Ptr(fmt.Sprintf("WindowsAgent.ScreenOSD.MessageTest.%d", proc))
	inst := win.GetModuleHandle(nil)
	wc := win.WNDCLASSEX{HInstance: inst, LpszClassName: cls, LpfnWndProc: proc}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if win.RegisterClassEx(&wc) == 0 {
		t.Fatal("register test window")
	}
	defer func() { user.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(cls)), uintptr(inst)) }()
	h := win.CreateWindowEx(0, cls, nil, 0, 0, 0, 0, 0, win.HWND_MESSAGE, 0, inst, nil)
	if h == 0 {
		t.Fatal("create test window")
	}
	defer win.DestroyWindow(h)
	if win.SetTimer(h, 1, 3000, 0) == 0 {
		t.Fatal("create timeout")
	}
	result := make(chan uintptr, 1)
	go func() {
		time.Sleep(60 * time.Millisecond)
		result <- win.SendMessage(h, nested, 0, 0)
		win.PostMessage(h, posted, 7, 9)
		win.PostMessage(h, done, 0, 0)
	}()
	if err := PumpMessages(); err != nil {
		t.Fatal(err)
	}
	if got := <-result; got != uintptr(depth*(depth+1)/2%256) || calls != 1 || !completed {
		t.Fatalf("reentrant callback=%d posted messages=%d", got, calls)
	}
}
