package clipboardcopy

import (
	"errors"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/lxn/win"
)

type systemClipboard struct{}

var (
	user32         = syscall.NewLazyDLL("user32.dll")
	openClipboard  = user32.NewProc("OpenClipboard")
	sequenceNumber = user32.NewProc("GetClipboardSequenceNumber")
	clipboardOwner = user32.NewProc("GetClipboardOwner")
	windowPID      = user32.NewProc("GetWindowThreadProcessId")
	globalSize     = syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalSize")
)

func (systemClipboard) sequence() uint32 {
	v, _, _ := sequenceNumber.Call()
	return uint32(v)
}

func (c systemClipboard) read(seq, pid uint32) (text string, err error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ok, _, cause := openClipboard.Call(0); ok == 0 {
		return "", openError(cause.(syscall.Errno))
	}
	defer func() {
		if !win.CloseClipboard() {
			err = errors.Join(err, errors.New("CloseClipboard failed"))
		}
	}()
	if c.sequence() != seq {
		return "", errors.New("clipboard update superseded")
	}
	owner, _, _ := clipboardOwner.Call()
	if owner != 0 {
		var actual uint32
		windowPID.Call(owner, uintptr(unsafe.Pointer(&actual)))
		if actual != pid {
			return "", errors.New("unexpected clipboard owner")
		}
	}
	h := win.HGLOBAL(win.GetClipboardData(win.CF_UNICODETEXT))
	if h == 0 {
		return "", errors.New("no Unicode copy data")
	}
	size, _, _ := globalSize.Call(uintptr(h))
	if size < 2 || size > 65536 {
		return "", errors.New("invalid Unicode copy allocation")
	}
	p := win.GlobalLock(h)
	if p == nil {
		return "", errors.New("GlobalLock failed")
	}
	defer win.GlobalUnlock(h)
	data := unsafe.Slice((*uint16)(p), size/2)
	for i, v := range data {
		if v == 0 {
			return syscall.UTF16ToString(data[:i]), nil
		}
	}
	return "", errors.New("unterminated Unicode copy")
}
