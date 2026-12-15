package screenparser

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// Starting a console must not change the foreground being observed.
func configureWorker(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}
