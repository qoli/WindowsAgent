//go:build windows && amd64

package runtimeacceptance

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/actionprojection"
	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/watchdog"
)

// TestProjectionReadiness exercises the interactive overlay against an
// isolated event service. The deliberately rejected record never reaches
// the installed journal or a real application.
func TestProjectionReadiness(t *testing.T) {
	if *foregroundEXE == "" {
		t.Skip("opt in to interactive projection acceptance")
	}
	f := newFixture(t, "windows-action-osd.exe", "windows-event-web.exe", "windows-watchdog.exe")
	events := f.startEvents(t, "256", "0")
	page := loopback(t)
	addresses := map[string]string{"action-osd": loopback(t), "event-web": loopback(t)}
	procs := map[string]*process{}
	launch := func(id string) {
		args := []string{"--event-api-url", "http://" + f.events, "--event-token-file", f.token, "--log-file", filepath.Join(f.root, id+".log"), "--health-listen", addresses[id]}
		if id == "event-web" {
			args = append(args, "--listen", page)
		}
		procs[id] = f.launch(t, "windows-"+id+".exe", args...)
	}
	check := func(id, expected string, cursor uint64) {
		t.Helper()
		var last actionprojection.Status
		for until := time.Now().Add(12 * time.Second); time.Now().Before(until); {
			p := procs[id]
			select {
			case <-p.done:
				t.Fatalf("%s exited: %v", id, p.err)
			default:
			}
			r, err := f.http.Get("http://" + addresses[id] + "/healthz")
			if err == nil {
				var state actionprojection.Status
				err = json.NewDecoder(r.Body).Decode(&state)
				r.Body.Close()
				requireOK(t, err)
				last = state
				if state.PID == p.cmd.Process.Pid && state.Status == expected && state.Cursor == cursor {
					if (expected == "ok") != (r.StatusCode == http.StatusOK) || (expected == "blocked" && (state.Reason != "event_rejected" || state.FailedSequence != cursor+1)) || (id == "action-osd" && state.WindowAgeMS == nil) {
						t.Fatalf("%s unexpected %d %+v", id, r.StatusCode, state)
					}
					return
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("%s expected %s cursor %d, got %+v", id, expected, cursor, last)
	}
	interactive := true
	cfg := watchdog.Config{SchemaVersion: 1, CheckIntervalMS: 300}
	for id, addr := range addresses {
		launch(id)
		check(id, "ok", 0)
		cfg.Targets = append(cfg.Targets, watchdog.Target{ID: id, DesiredState: "running", FailureThreshold: 2, Probes: []watchdog.ProbeConfig{
			{Type: "process", ExecutablePath: procs[id].cmd.Path, RequireInteractiveSession: &interactive},
			{Type: "http-json", URL: "http://" + addr + "/healthz", ExpectedJSONStatus: "ok", ExpectedStatusCode: 200, TimeoutMS: 1500},
		}, Recovery: watchdog.RecoveryConfig{ScheduledTaskName: "nonexistent-" + filepath.Base(f.root) + "-" + id, ExpectedTaskDescription: "isolated projection test", MaxAttempts: 1, AttemptWindowMS: 60000, BackoffMS: 1000, ActionTimeoutMS: 5000, StartupGraceMS: 5000}})
	}
	f.ready(t, procs["event-web"], page)
	events.stop(t)
	for id := range addresses {
		check(id, "degraded", 0)
	}
	f.startEvents(t, "256", "0")
	for id := range addresses {
		check(id, "ok", 0)
	}
	t.Log("both consumers detected disconnect and reconnected with an idle stream")
	statusPath := filepath.Join(f.root, "status.json")
	configPath := filepath.Join(f.root, "config.json")
	b, err := json.Marshal(cfg)
	requireOK(t, err)
	write(t, configPath, string(b))
	owner := f.launch(t, "windows-watchdog.exe", "--config", configPath, "--status-file", statusPath, "--log-file", filepath.Join(f.root, "monitor.log"))
	verify := func(expected string) {
		t.Helper()
		var st watchdog.Status
		for until := time.Now().Add(8 * time.Second); time.Now().Before(until); {
			data, err := os.ReadFile(statusPath)
			if err == nil && json.Unmarshal(data, &st) == nil && st.Watchdog.PID == owner.cmd.Process.Pid && st.Watchdog.State == watchdog.StateIdle && len(st.Targets) == 2 {
				count := 0
				for _, target := range st.Targets {
					if target.RestartAttempts != 0 {
						t.Fatalf("unexpected restart %s", target.ID)
					}
					if target.State == expected {
						count++
					}
				}
				if count == 2 {
					return
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("expected %s, observed %+v", expected, st)
	}
	verify(watchdog.StateHealthy)
	prev := uint64(0)
	req := eventstream.AppendRequest{ExpectedPreviousSequence: &prev, SessionID: "act_probe", Stream: "action.runs", Type: "action.started", ObservedAt: time.Now().UTC(),
		Source:     eventstream.Source{ModuleID: "fixture/stream", InstanceID: "act_probe", Runtime: "fixture-v1"},
		Foreground: eventstream.Foreground{ExecutableName: "Fixture.exe", Revision: 1}, CorrelationID: "act_probe",
		Payload: json.RawMessage(`{"state":"RUNNING","actionId":"fixture/stream","lifecycle":"linear","interruptible":true,"futureField":true}`)}
	_, err = f.client.Append(context.Background(), req)
	requireOK(t, err)
	for id := range addresses {
		check(id, "blocked", 0)
	}
	verify(watchdog.StateRepairRequired)
	time.Sleep(1200 * time.Millisecond)
	verify(watchdog.StateRepairRequired)
	owner.stop(t)
	for id, p := range procs {
		p.stop(t)
		launch(id)
		check(id, "blocked", 0)
	}
	t.Log("live and startup replay blocked at event 1, both cursors preserved, zero restart attempts")
}
