//go:build windows && amd64

package runtimeacceptance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/actionprojection"
	"github.com/qoli/WindowsAgent/internal/actionsequence"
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
		}, Recovery: watchdog.RecoveryConfig{ScheduledTaskName: fmt.Sprintf("nonexistent-projection-%d-%s", time.Now().UnixNano(), id), ExpectedTaskDescription: "isolated projection test", MaxAttempts: 1, AttemptWindowMS: 60000, BackoffMS: 1000, ActionTimeoutMS: 5000, StartupGraceMS: 5000}})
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
	// The default replay window now begins in the middle of a valid
	// sequence, with its start in a different journal segment.
	for _, p := range procs {
		p.stop(t)
	}
	cursor := appendProjectionSequence(t, f)
	for id := range addresses {
		launch(id)
		check(id, "ok", cursor)
	}
	t.Logf("both consumers reconstructed a completed sequence through %d", cursor)
	statusPath := filepath.Join(f.root, "status.json")
	configPath := filepath.Join(f.root, "config.json")
	b, err := json.Marshal(cfg)
	requireOK(t, err)
	write(t, configPath, string(b))
	owner := f.launch(t, "windows-watchdog.exe", "--config", configPath, "--status-file", statusPath, "--log-file", filepath.Join(f.root, "monitor.log"))
	verify := func(expected string, attempts uint64) {
		t.Helper()
		var st watchdog.Status
		for until := time.Now().Add(8 * time.Second); time.Now().Before(until); {
			data, err := os.ReadFile(statusPath)
			if err == nil && json.Unmarshal(data, &st) == nil && st.Watchdog.PID == owner.cmd.Process.Pid && st.Watchdog.State == watchdog.StateIdle && len(st.Targets) == 2 {
				count := 0
				for _, target := range st.Targets {
					if target.RestartAttempts > attempts {
						t.Fatalf("unexpected restart %s", target.ID)
					}
					if target.State == expected && target.RestartAttempts == attempts &&
						(attempts == 0 || strings.Contains(target.Detail, "is missing")) {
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
	verify(watchdog.StateHealthy, 0)
	prev := uint64(0)
	req := eventstream.AppendRequest{ExpectedPreviousSequence: &prev, SessionID: "act_probe", Stream: "action.runs", Type: "action.started", ObservedAt: time.Now().UTC(),
		Source:     eventstream.Source{ModuleID: "fixture/stream", InstanceID: "act_probe", Runtime: "fixture-v1"},
		Foreground: eventstream.Foreground{ExecutableName: "Fixture.exe", Revision: 1}, CorrelationID: "act_probe",
		Payload: json.RawMessage(`{"state":"RUNNING","actionId":"fixture/stream","lifecycle":"linear","interruptible":true,"futureField":true}`)}
	_, err = f.client.Append(context.Background(), req)
	requireOK(t, err)
	for id := range addresses {
		check(id, "blocked", cursor)
	}
	verify(watchdog.StateRepairRequired, 0)
	time.Sleep(1200 * time.Millisecond)
	verify(watchdog.StateRepairRequired, 0)
	owner.stop(t)
	for id, p := range procs {
		p.stop(t)
		launch(id)
		check(id, "blocked", cursor)
	}
	t.Logf("live and startup replay blocked at event %d, both cursors preserved, zero restart attempts", cursor+1)

	// No fixture tasks were registered. A real COM GetTask lookup should
	// classify that absence once and leave the target for operator repair.
	for _, p := range procs {
		p.stop(t)
	}
	owner = f.launch(t, "windows-watchdog.exe", "--config", configPath, "--status-file", statusPath, "--log-file", filepath.Join(f.root, "missing.log"))
	verify(watchdog.StateRepairRequired, 1)
	time.Sleep(1200 * time.Millisecond)
	verify(watchdog.StateRepairRequired, 1)
	t.Log("missing registrations require repair after one lookup per target")
}

func appendProjectionSequence(t *testing.T, f *fixture) uint64 {
	t.Helper()
	var cursor uint64
	appendRecord := func(kind, payload string) {
		t.Helper()
		req := eventstream.AppendRequest{
			ExpectedPreviousSequence: &cursor, SessionID: "act_series", Stream: "action.runs", Type: kind, ObservedAt: time.Now().UTC(),
			Source:     eventstream.Source{ModuleID: actionsequence.ActionID, InstanceID: "act_series", Runtime: "fixture-v1"},
			Foreground: eventstream.Foreground{ExecutableName: "Fixture.exe", Revision: 1}, CorrelationID: "act_series", Payload: json.RawMessage(payload),
		}
		event, err := f.client.Append(context.Background(), req)
		requireOK(t, err)
		cursor = event.Sequence
	}
	appendRecord("action.started", `{"state":"RUNNING","actionId":"system/ephemeral-action-sequence","lifecycle":"linear","interruptible":true}`)
	appendRecord(actionsequence.EventStarted, `{"stepCount":1}`)
	appendRecord(actionsequence.EventStepStarted, `{"step":1,"totalSteps":1,"actionId":"fixture/a","childExecutionId":"act_child","completion":"stream"}`)
	for i := 0; i < 350; i++ {
		appendRecord(actionsequence.EventChildEvent, `{"step":1,"actionId":"fixture/a","childExecutionId":"act_child","type":"action.fixture","payload":{}}`)
	}
	appendRecord(actionsequence.EventChildOutput, `{"step":1,"actionId":"fixture/a","childExecutionId":"act_child","output":{}}`)
	appendRecord(actionsequence.EventStepCompleted, `{"step":1,"totalSteps":1,"actionId":"fixture/a","childExecutionId":"act_child"}`)
	appendRecord("action.completed", `{"state":"COMPLETED"}`)
	return cursor
}
