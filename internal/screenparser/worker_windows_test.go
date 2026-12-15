package screenparser

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

func TestConsoleWorkerHasNoWindow(t *testing.T) {
	cmd := new(exec.Cmd)
	configureWorker(cmd)
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.HideWindow || cmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatal("worker could steal foreground")
	}
}
