package watchdog

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestStopGuard(t *testing.T) {
	root := t.TempDir()
	g := &StopGuard{Directory: "app", Field: "state", Value: "stopped"}
	r := testRecoveryRequest()
	r.ExecutablePath = filepath.Join(root, "test.exe")
	r.StopGuard = g
	if err := os.Mkdir(filepath.Join(root, g.Directory), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, g.Directory, "status.json"), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	inspector := &fakeProcessInspector{}
	o, err := NewTargetObserver(http.DefaultClient, inspector)
	if err != nil {
		t.Fatal(err)
	}
	target := Target{StopGuard: g, Probes: []ProbeConfig{{Type: "process", ExecutablePath: r.ExecutablePath, RequireInteractiveSession: &r.RequireInteractiveSession}}}
	ctx := context.Background()
	if _, err := o.Observe(ctx, target); err == nil {
		t.Fatal("missing status must block recovery")
	}
	for _, body := range []string{strings.Repeat(" ", 8192) + `{"state":"idle"}`, "", `{}`, `{"state":"stopped","state":"idle"}`, `{"state":3}`} {
		write(body)
		if _, err := o.Observe(ctx, target); err == nil {
			t.Fatalf("accepted %s", body)
		}
	}
	write(`{"state":"inactive"}`)
	if v, err := o.Observe(ctx, target); err != nil || v.Stopped || v.Healthy {
		t.Fatal(v, err)
	}
	task := &fakeScheduledTask{description: "owned", states: []uint32{3}, beforeVerify: func(bool) { write(`{"state":"stopped"}`) }}
	if err := restartScheduledTask(ctx, r, task); err == nil || slices.Contains(task.calls, "run") {
		t.Fatal(err, task.calls)
	}
	v, err := o.Observe(ctx, target)
	if err != nil || !v.Stopped || v.Healthy {
		t.Fatal(v, err)
	}
	cfg, _ := ParseConfig([]byte(validConfigJSON()))
	cfg.Targets[0].StopGuard = g
	if cfg.Validate() == nil {
		t.Fatal("accepted non-process probe")
	}
	cfg.Targets[0].Probes = cfg.Targets[0].Probes[:1]
	g.Directory = "../other"
	if cfg.Validate() == nil {
		t.Fatal("accepted traversal")
	}
	g.Directory = "app"
	rec := &fakeRecoverer{}
	obs := &fakeObserver{observation: v}
	e, err := NewEngine(cfg, obs, rec, &memoryStatusSink{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := e.Cycle(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if rec.calls != 0 || e.targets["event-stream"].status.State != StateStopped {
		t.Fatal("restarted stopped target")
	}
	inspector.processes = []ProcessInfo{{PID: 15, SessionID: 1}}
	obs.observation, err = o.Observe(ctx, target)
	if err != nil || !obs.observation.Healthy || e.Cycle(ctx) != nil || e.targets["event-stream"].status.State != StateHealthy {
		t.Fatal("manual resume failed")
	}
}

func TestIntentTargetHasOneStartupOwner(t *testing.T) {
	data, err := os.ReadFile("../../scripts/configure-windows-intent-watchdog.ps1")
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	for _, required := range []string{"stopGuard=@{directory='F9'; field='registration'; value='stopped'}", "-LogonType Interactive -RunLevel Limited", "-MultipleInstances IgnoreNew", "[int]$Task.Settings.RestartCount -ne 0", "Assert-ListenerTask", "Start-Checked $old", "[IO.File]::Replace", "--validate-only"} {
		if !strings.Contains(script, required) {
			t.Fatalf("missing %q", required)
		}
	}
	for _, forbidden := range []string{"New-ScheduledTaskTrigger", "-RestartCount", "Start-Process -FilePath $binary", "Stop-Process"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("unexpected competing control %q", forbidden)
		}
	}
}
