package watchdog

import (
	"context"
	"fmt"
	"time"
)

const progressInterval = time.Second

func (e *Engine) progress() error {
	if err := e.sink.Write(e.snapshot(StateObserving, e.cycleStarted, e.lastCompleted)); err != nil {
		return fmt.Errorf("write watchdog observing state: %w", err)
	}
	e.lastProgress = e.clock.Now()
	return nil
}

func observedPID(status TargetStatus) uint32 {
	for _, probe := range status.Observation {
		data, _ := probe.(map[string]any)
		if pid, ok := data["pid"].(uint32); ok {
			return pid
		}
	}
	return 0
}

// Most cycles only publish IDLE. While waiting on an unusually slow probe
// publish OBSERVING with the previous completed time. The timer can only
// inspect frozen state. Join it before touching any target or the sink again.
func (e *Engine) probe(ctx context.Context, target Target) (Observation, error, error) {
	if e.cycleObserver == nil {
		e.cycleObserver = e.observer
		if factory, ok := e.observer.(interface{ newCycle() Observer }); ok {
			e.cycleObserver = factory.newCycle()
		}
	}
	done := make(chan error, 1)
	timer := time.AfterFunc(progressInterval-e.clock.Now().Sub(e.lastProgress), func() {
		done <- e.sink.Write(e.snapshot(StateObserving, e.cycleStarted, e.lastCompleted))
	})
	result, err := e.cycleObserver.Observe(ctx, target)
	if !timer.Stop() {
		if writeErr := <-done; writeErr != nil {
			return Observation{}, nil, fmt.Errorf("write watchdog slow probe state: %w", writeErr)
		}
		e.lastProgress = e.clock.Now()
	}
	return result, err, nil
}
