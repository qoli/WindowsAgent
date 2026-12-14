//go:build windows

package assistbackend

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"unsafe"

	"github.com/lxn/win"
	"github.com/qoli/WindowsAgent/internal/bootstrap"
	"golang.org/x/sys/windows"
)

// SHELLEXECUTEINFOW. SEE_MASK_NOCLOSEPROCESS provides a handle to the
// locally elevated copy, so a UAC launch is never reported as success.
type shellExecuteInfo struct {
	Size, Mask                        uint32
	Window                            uintptr
	Verb, File, Parameters, Directory *uint16
	Show                              int32
	Instance, IDList                  uintptr
	Class                             *uint16
	ClassKey                          uintptr
	HotKey                            uint32
	Icon                              uintptr
	Process                           windows.Handle
}

func elevate(ctx context.Context, id string, o bootstrap.Offer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	args, err := handoff(id, o)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	var info shellExecuteInfo
	info.Size = uint32(unsafe.Sizeof(info))
	info.Mask = 0x40 | 0x100 // NOCLOSEPROCESS | NOASYNC
	info.Verb, _ = windows.UTF16PtrFromString("runas")
	info.File, err = windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	info.Parameters, err = windows.UTF16PtrFromString(strings.Join(args, " "))
	if err != nil {
		return err
	}
	proc := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")
	result, _, callErr := proc.Call(uintptr(unsafe.Pointer(&info)))
	if result == 0 || info.Process == 0 {
		return fmt.Errorf("local installation approval: %w", callErr)
	}
	defer windows.CloseHandle(info.Process)
	// The installer has its own execution deadline and owns rollback. A
	// network timeout cannot safely remove a stage while this process reads it.
	for {
		n, err := windows.WaitForSingleObject(info.Process, windows.INFINITE)
		if err != nil {
			return err
		}
		if n == windows.WAIT_OBJECT_0 {
			break
		}
		return errors.New("local setup completion unknown, inspect installation before retrying")
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.Process, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("local setup failed with exit code %d", code)
	}
	return nil
}

// Keep sensitive installer diagnostics on the PC.
func ShowInstallFailure(err error) {
	title, _ := windows.UTF16PtrFromString("WindowsAgent setup failed")
	message, _ := windows.UTF16PtrFromString(err.Error())
	win.MessageBox(0, message, title, win.MB_OK|win.MB_ICONERROR)
}
