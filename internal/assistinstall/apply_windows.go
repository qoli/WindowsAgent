//go:build windows

package assistinstall

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	installerscripts "github.com/qoli/WindowsAgent/scripts"
)

func runInstaller(ctx context.Context, request Request, script string) error {
	scriptDir, err := os.MkdirTemp("", "windowsagent-install-*")
	if err != nil {
		return fmt.Errorf("create WindowsAgent installer directory: %w", err)
	}
	defer os.RemoveAll(scriptDir)
	scripts := map[string]string{
		"install.ps1":                       script,
		"verify-runtime.ps1":                verifyRuntimeScript,
		"install-windows-capture-agent.ps1": installerscripts.InstallWindowsCaptureAgent,
		"install-windows-sftp.ps1":          installerscripts.InstallWindowsSFTP,
		"install-windows-watchdog.ps1":      installerscripts.InstallWindowsWatchdog,
	}
	for name, contents := range scripts {
		if err := os.WriteFile(filepath.Join(scriptDir, name), []byte(contents), 0o600); err != nil {
			return fmt.Errorf("write WindowsAgent installer script %s: %w", name, err)
		}
	}
	scriptPath := filepath.Join(scriptDir, "install.ps1")
	command := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", scriptPath)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	command.Env = append(os.Environ(),
		"WINDOWSAGENT_SETUP_OPERATION="+string(request.Operation),
		"WINDOWSAGENT_RELEASE_STAGE="+request.StageDir,
		"WINDOWSAGENT_RELEASE_CATALOG="+request.CatalogPath,
		"WINDOWSAGENT_INSTALL_DATA_DIR="+request.DataDir,
		fmt.Sprintf("WINDOWSAGENT_WATCHDOG_START_AT_LOGON=%t", request.WatchdogStartAtLogon),
		fmt.Sprintf("WINDOWSAGENT_ENABLE_SFTP=%t", request.EnableSFTP),
	)
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("apply WindowsAgent release: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}
