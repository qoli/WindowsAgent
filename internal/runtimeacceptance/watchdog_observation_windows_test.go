//go:build windows && amd64

package runtimeacceptance

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/watchdog"
)

// A real local socket, status file and isolated GUI Watchdog exercise both
// alert edges. The probe targets this runner. No real task is registered.
func TestWatchdogIncompleteResponse(t *testing.T) {
	f := newFixture(t, "windows-watchdog.exe")
	var truncate atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if truncate.Load() {
			w.Header().Set("Content-Length", "200")
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer server.Close()
	exe, err := os.Executable()
	requireOK(t, err)
	interactive := true
	cfg := watchdog.Config{SchemaVersion: 1, CheckIntervalMS: 250, Targets: []watchdog.Target{{
		ID: "response-fixture", DesiredState: "running", FailureThreshold: 2,
		Probes: []watchdog.ProbeConfig{
			{Type: "process", ExecutablePath: exe, RequireInteractiveSession: &interactive},
			{Type: "http-json", URL: server.URL + "/healthz", TimeoutMS: 1000, ExpectedStatusCode: 200, ExpectedJSONStatus: "ok"},
		},
		Recovery: watchdog.RecoveryConfig{ScheduledTaskName: "absent-" + filepath.Base(f.root), ExpectedTaskDescription: "fixture", MaxAttempts: 1, AttemptWindowMS: 60000, BackoffMS: 1000, ActionTimeoutMS: 3000, StartupGraceMS: 3000},
	}}}
	data, err := json.Marshal(cfg)
	requireOK(t, err)
	cfgPath, statusPath, logPath := filepath.Join(f.root, "config.json"), filepath.Join(f.root, "status.json"), filepath.Join(f.root, "watchdog.jsonl")
	write(t, cfgPath, string(data))
	owner := f.launch(t, "windows-watchdog.exe", "--config", cfgPath, "--status-file", statusPath, "--log-file", logPath)
	wait := func(broken bool, minimum uint64) watchdog.TargetStatus {
		t.Helper()
		for until := time.Now().Add(8 * time.Second); time.Now().Before(until); time.Sleep(35 * time.Millisecond) {
			var s watchdog.Status
			raw, err := os.ReadFile(statusPath)
			if err != nil || json.Unmarshal(raw, &s) != nil || s.Watchdog.PID != owner.cmd.Process.Pid || s.Watchdog.State != watchdog.StateIdle || len(s.Targets) != 1 {
				continue
			}
			v := s.Targets[0]
			if v.RestartAttempts != 0 || v.ConsecutiveFailures != 0 {
				t.Fatalf("unnecessary recovery for %s", v.State)
			}
			if v.ObservationErrors < minimum || v.ObservationAlert != broken {
				continue
			}
			if broken && v.State == watchdog.StateObservationFailed && v.ConsecutiveObservationErrors >= 6 {
				return v
			}
			if !broken && v.State == watchdog.StateHealthy && v.ConsecutiveObservationErrors == 0 {
				return v
			}
		}
		t.Fatalf("missing alert state %v", broken)
		return watchdog.TargetStatus{}
	}
	wait(false, 0)
	truncate.Store(true)
	fail := wait(true, 6)
	truncate.Store(false)
	healthy := wait(false, fail.ObservationErrors)
	b, err := os.ReadFile(logPath)
	requireOK(t, err)
	for _, name := range []string{"watchdog_observation_alert", "watchdog_observation_alert_cleared"} {
		if bytes.Count(b, []byte(`"msg":"`+name+`"`)) != 1 {
			t.Fatalf("expected one %s", name)
		}
	}
	t.Logf("truncated responses=%d, one alert and clear, healthy, no recovery", healthy.ObservationErrors)
}
