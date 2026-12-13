//go:build windows

package runtimeacceptance

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/invocation"
	"github.com/qoli/WindowsAgent/internal/windowsexec"
	"golang.org/x/sys/windows"
)

const helperEnv = "WINDOWSAGENT_NATIVE_ACCEPTANCE_CHILD"

// This bounded test child is the only process submitted to Windows execution.
// Its parent observes the actual kernel handle before and after the stop.
func executionHelper(t *testing.T) {
	requireOK(t, os.WriteFile("ready.tmp", []byte(strconv.Itoa(os.Getpid())), 0600))
	requireOK(t, os.Rename("ready.tmp", "ready.pid"))
	time.Sleep(30 * time.Second)
	t.Fatal("test child outlived cancellation")
}

func (a *agent) verifyExecutionStop(t *testing.T, proxy *faultProxy) {
	t.Helper()
	executable, err := os.Executable()
	requireOK(t, err)
	dir := filepath.Join(a.root, "owned-child")
	requireOK(t, os.Mkdir(dir, 0700))
	body, err := json.Marshal(windowsexec.Request{SchemaVersion: windowsexec.SchemaVersion, Operation: windowsexec.OperationRun,
		Executable: executable, Argv: []string{"-test.run=^TestInteractiveRuntime$"}, Cwd: dir,
		Env: map[string]string{helperEnv: "1"}, Window: windowsexec.WindowHidden, TimeoutMilliseconds: 20000})
	requireOK(t, err)
	started := a.invoke(t, "/v1/executions/invoke", string(body), http.StatusAccepted)
	if started.Stop == nil || started.Runtime != windowsexec.RuntimeID || started.RuleVersion != nil {
		t.Fatal("invalid execution start")
	}
	var pid uint64
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(filepath.Join(dir, "ready.pid")); err == nil {
			pid, err = strconv.ParseUint(string(raw), 10, 32)
			requireOK(t, err)
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("execution helper did not start")
	}
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	requireOK(t, err)
	defer windows.CloseHandle(handle)
	before, err := windows.WaitForSingleObject(handle, 0)
	requireOK(t, err)
	if before != uint32(windows.WAIT_TIMEOUT) {
		t.Fatal("helper already exited before cancellation")
	}
	gate := proxy.pause(t, "action.cancelled")
	a.request(t, started.Stop.URL, "{}", http.StatusAccepted)
	gate.wait(t, started.InvocationID)
	after, err := windows.WaitForSingleObject(handle, 0)
	requireOK(t, err)
	if after != windows.WAIT_OBJECT_0 {
		t.Fatal("cancellation published before process exit")
	}
	gate.release()
	a.verify(t, started, invocation.StateCancelled)
	t.Log("owned Windows child exited before terminal cancellation acknowledgement")
}
