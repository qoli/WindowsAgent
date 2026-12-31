//go:build windows && amd64

package itemtip

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

const steamImage = "PathOfExileSteam.exe"

type session struct {
	h    windows.Handle
	hwnd win.HWND
	pid  uint32
}

func (s *session) current() bool {
	var pid uint32
	if s.hwnd == 0 || win.GetForegroundWindow() != s.hwnd {
		return false
	}
	win.GetWindowThreadProcessId(s.hwnd, &pid)
	return pid != 0 && pid == s.pid
}

// The caller supplies an expected identity, never a target. Resolve the only
// permitted process from this interactive desktop's current foreground window.
func openCurrent(expectedWindow uintptr, expectedPID uint32) (*session, error) {
	h := win.GetForegroundWindow()
	var pid uint32
	win.GetWindowThreadProcessId(h, &pid)
	if h == 0 || pid == 0 || uintptr(h) != expectedWindow || pid != expectedPID {
		return nil, ErrFocus
	}
	s := &session{hwnd: h, pid: pid}
	var err error
	s.h, err = windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_VM_READ, false, pid)
	if err != nil {
		return nil, errors.New("open game read-only")
	}
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(s.h, 0, &buf[0], &n) != nil || !strings.EqualFold(filepath.Base(windows.UTF16ToString(buf[:n])), steamImage) || !s.current() {
		s.close()
		return nil, ErrFocus
	}
	return s, nil
}

func (s *session) close() { windows.CloseHandle(s.h) }

func (s *session) image() (uint64, uint64, error) {
	sh, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPMODULE, s.pid)
	if err != nil {
		return 0, 0, errors.New("game module unavailable")
	}
	defer windows.CloseHandle(sh)
	m := windows.ModuleEntry32{Size: uint32(unsafe.Sizeof(windows.ModuleEntry32{}))}
	if windows.Module32First(sh, &m) != nil || !strings.EqualFold(windows.UTF16ToString(m.Module[:]), steamImage) || !s.current() {
		return 0, 0, ErrFocus
	}
	return uint64(m.ModBaseAddr), uint64(m.ModBaseSize), nil
}

func (s *session) copyAt(at uint64, b []byte) error {
	var n uintptr
	if err := windows.ReadProcessMemory(s.h, uintptr(at), &b[0], uintptr(len(b)), &n); err != nil || n != uintptr(len(b)) {
		return errors.New("game view changed or inaccessible")
	}
	return nil
}

func (s *session) reader(ctx context.Context) *view {
	return &view{ctx: ctx, read: s.copyAt, current: s.current}
}

// Read observes one selected item. It opens no background process and keeps
// neither a game handle nor a previous selection after it returns.
func Read(ctx context.Context, expectedWindow uintptr, expectedPID uint32) (Panel, error) {
	if err := ctx.Err(); err != nil {
		return Panel{}, err
	}
	s, err := openCurrent(expectedWindow, expectedPID)
	if err != nil {
		return Panel{}, err
	}
	defer s.close()
	base, size, err := s.image()
	if err != nil {
		return Panel{}, err
	}
	v := s.reader(ctx)
	slot := v.stateSlot(base, size)
	if v.err != nil {
		return Panel{}, v.err
	}
	return v.observe(slot)
}
