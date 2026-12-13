package watchdog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func progressConfig(t *testing.T, n int) Config {
	t.Helper()
	cfg, err := ParseConfig([]byte(validConfigJSON()))
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < n; i++ {
		next := cfg.Targets[0]
		next.ID = fmt.Sprintf("test-%d", i)
		next.Probes = append([]ProbeConfig(nil), next.Probes...)
		next.Probes[0].ExecutablePath = `C:\Agent\` + next.ID + ".exe"
		next.Recovery.ScheduledTaskName = next.ID
		cfg.Targets = append(cfg.Targets, next)
	}
	return cfg
}

func TestStableCycleWritesOnceAndPublishesTransitions(t *testing.T) {
	cfg := progressConfig(t, 8)
	o := &fakeObserver{observation: Observation{Healthy: true, Detail: "ok", Data: map[string]any{"probe0": map[string]any{"pid": uint32(11)}}}}
	sink := &memoryStatusSink{}
	e, err := NewEngine(cfg, o, &fakeRecoverer{}, sink, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	run := func() {
		t.Helper()
		sink.statuses = nil
		if err := e.Cycle(context.Background()); err != nil {
			t.Fatal(err)
		}
		last := sink.statuses[len(sink.statuses)-1]
		if last.Watchdog.State != StateIdle || last.Watchdog.LastCycleCompletedAt == nil || len(last.Targets) != 8 {
			t.Fatal("incomplete cycle")
		}
	}
	run()
	if sink.statuses[0].Watchdog.State != StateObserving {
		t.Fatal("no initial progress")
	}
	for i := 0; i < 10; i++ {
		run()
		if len(sink.statuses) != 1 || o.calls != (i+2)*8 {
			t.Fatal("unexpected steady writes or missed observation", len(sink.statuses), o.calls)
		}
	}
	o.observation.Data = map[string]any{"probe0": map[string]any{"pid": uint32(12)}}
	run()
	if len(sink.statuses) != 9 {
		t.Fatal("missing PID transitions", len(sink.statuses))
	}
	o.err = errors.New("permission denied")
	run()
	if len(sink.statuses) != 9 || sink.statuses[0].Targets[0].State != StateObservationFailed {
		t.Fatal("missing observation errors")
	}
	o.err = nil
	run()
	if len(sink.statuses) != 9 || sink.statuses[0].Targets[0].State != StateHealthy {
		t.Fatal("missing recovery")
	}
}

type progressSink chan Status

func (s progressSink) Write(v Status) error { s <- v; return nil }

func TestProbeInProgressNeverLooksLikeNewCompletedCycle(t *testing.T) {
	o := &fakeObserver{observation: Observation{Healthy: true}}
	sink := make(progressSink, 10)
	e, err := NewEngine(progressConfig(t, 1), o, &fakeRecoverer{}, sink, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err = e.Cycle(context.Background()); err != nil {
		t.Fatal(err)
	}
	for len(sink) > 0 {
		<-sink
	}
	last := e.lastCompleted
	var progress Status
	o.onObserve = func() {
		select {
		case progress = <-sink:
		case <-time.After(3 * time.Second):
			t.Fatal("no slow probe progress")
		}
	}
	if err = e.Cycle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if progress.Watchdog.State != StateObserving || progress.Watchdog.LastCycleCompletedAt == nil || !progress.Watchdog.LastCycleCompletedAt.Equal(last) {
		t.Fatal(progress.Watchdog)
	}
	if len(sink) != 1 || (<-sink).Watchdog.State != StateIdle {
		t.Fatal("late or missing final write")
	}
}

func TestFailureSeriesPreservesCauseTimesAndCounts(t *testing.T) {
	var logs bytes.Buffer
	o := &fakeObserver{err: errors.New("denied")}
	r := &fakeRecoverer{}
	e, err := NewEngine(progressConfig(t, 1), o, r, &memoryStatusSink{}, slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	e.clock = clock
	for i := 0; i < 65; i++ {
		if i == 62 {
			o.err = errors.New("switched")
		}
		if i == 64 {
			o.err = nil
			o.observation.Healthy = true
		}
		if err = e.Cycle(context.Background()); err != nil {
			t.Fatal(err)
		}
		clock.now = clock.now.Add(time.Second)
	}
	s := logs.String()
	if strings.Count(s, "watchdog_observation_failed") != 2 || strings.Count(s, "watchdog_failure_summary") != 3 || r.calls != 0 {
		t.Fatal(s)
	}
	for _, want := range []string{`"first_at":"2026-01-01T00:00:00Z"`, `"last_at":"2026-01-01T00:01:01Z"`, `"occurrences":62`, `"occurrences":2`, `"final":true`, `"final":false`} {
		if !strings.Contains(s, want) {
			t.Fatal(want, s)
		}
	}
}

type cycleCounter struct {
	newCount int
	calls    int
}

func (c *cycleCounter) newCycle() Observer { c.newCount++; return c }
func (c *cycleCounter) Observe(_ context.Context, _ Target) (Observation, error) {
	c.calls++
	return Observation{Healthy: c.calls != 1}, nil
}
func TestSnapshotScopeEndsAfterTaskMutation(t *testing.T) {
	c := &cycleCounter{}
	r := &fakeRecoverer{}
	e, err := NewEngine(progressConfig(t, 8), c, r, &memoryStatusSink{}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err = e.Cycle(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if c.newCount != 3 || c.calls != 16 || r.calls != 1 {
		t.Fatal(c.newCount, c.calls, r.calls)
	}
}
