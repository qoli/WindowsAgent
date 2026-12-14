//go:build windows

// Package assistpowershell runs the local WindowsAgent installation scripts
// with Windows PowerShell, independent of the operator's interactive shell.
package assistpowershell

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func File(ctx context.Context, script string) (*exec.Cmd, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	exe := filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe")
	command := exec.CommandContext(ctx, exe, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	// A Go process launched by pwsh inherits its PowerShell 7 module paths.
	// Let Windows PowerShell construct its own compatible search path.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(key, "PSModulePath") {
			command.Env = append(command.Env, entry)
		}
	}
	return command, nil
}
