//go:build darwin || linux

package qwen4

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func visionPair() (*os.File, *os.File, error) {
	// Darwin has no SOCK_CLOEXEC. Never let a concurrent fork inherit either
	// endpoint. An extra open writer would prevent EOF at shutdown.
	syscall.ForkLock.RLock()
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err == nil {
		unix.CloseOnExec(pair[0])
		unix.CloseOnExec(pair[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, nil, err
	}
	for _, fd := range pair {
		for _, option := range []int{unix.SO_SNDBUF, unix.SO_RCVBUF} {
			if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, option, 512<<10); err != nil {
				unix.Close(pair[0])
				unix.Close(pair[1])
				return nil, nil, err
			}
		}
	}
	return os.NewFile(uintptr(pair[0]), "vision-parent"), os.NewFile(uintptr(pair[1]), "vision-child"), nil
}
