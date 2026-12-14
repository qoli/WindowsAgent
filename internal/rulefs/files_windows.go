package rulefs

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func openRead(name string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	var info windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(h, &info)
	if err != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		windows.CloseHandle(h)
		return nil, errors.New("invalid Rule metadata handle")
	}
	return os.NewFile(uintptr(h), name), nil
}

// FileRenameInfoEx with POSIX semantics keeps existing handles readable and
// publishes the new name in one operation. MoveFileEx can return ACCESS_DENIED
// on an open destination even when its readers share DELETE access.
func replace(temp, name string) error {
	old, err := windows.UTF16PtrFromString(temp)
	if err != nil {
		return err
	}
	absolute, err := filepath.Abs(name)
	if err != nil {
		return err
	}
	target, err := windows.UTF16FromString(absolute)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(old, windows.DELETE|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_WRITE_THROUGH, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)

	// FILE_RENAME_INFO has pointer-sized padding and a variable UTF-16 tail.
	type renameInfo struct {
		flags  uint32
		root   windows.Handle
		length uint32
		name   [1]uint16
	}
	n := len(target) - 1
	// The Win32 path conversion consumes the trailing NUL even though the
	// byte count in the native structure excludes that terminator.
	size := int(unsafe.Offsetof(renameInfo{}.name)) + len(target)*2
	data := make([]byte, size)
	info := (*renameInfo)(unsafe.Pointer(&data[0]))
	info.flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	info.length = uint32(n * 2)
	copy(unsafe.Slice(&info.name[0], len(target)), target)
	if err = windows.SetFileInformationByHandle(h, windows.FileRenameInfoEx, &data[0], uint32(size)); err != nil {
		return &os.LinkError{Op: "replace Rule metadata", Old: temp, New: name, Err: err}
	}
	return windows.FlushFileBuffers(h)
}

func lock(f *os.File, exclusive, wait bool) error {
	flags := uint32(0)
	if exclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	if !wait {
		flags |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}
	err := windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, &windows.Overlapped{})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return ErrBusy
	}
	return err
}
