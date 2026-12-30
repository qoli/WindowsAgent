package watchdog

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	taskStateReady   uint32 = 3
	taskStateRunning uint32 = 4
)

var errTaskIdentity = errors.New("scheduled task identity rejected")

// A recovery has no separate path or session policy in JSON. These values
// come only from the target's validated process probe and current observation.
type RecoveryRequest struct {
	StopGuard *StopGuard
	RecoveryConfig
	ExecutablePath            string
	RequireInteractiveSession bool
	ObservedPID               uint32
}

type scheduledTask interface {
	Verify(context.Context, RecoveryRequest, bool) error
	State() (uint32, error)
	Stop() error
	Run() error
}

func restartScheduledTask(ctx context.Context, recovery RecoveryRequest, task scheduledTask) (result error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	verify := func(stopping bool) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := task.Verify(ctx, recovery, stopping); err != nil {
			return fmt.Errorf("verify scheduled task %q: %w", recovery.ScheduledTaskName, err)
		}
		return ctx.Err()
	}
	state, err := task.State()
	if err != nil {
		return fmt.Errorf("read scheduled task %q state: %w", recovery.ScheduledTaskName, err)
	}
	if state == taskStateRunning {
		// State and Stop are separate synchronous COM calls. Cancellation
		// while reading state must not turn into a new mutating call.
		if err := verify(true); err != nil {
			return err
		}
		if err := task.Stop(); err != nil {
			return fmt.Errorf("stop scheduled task %q: %w", recovery.ScheduledTaskName, err)
		}
		defer func() {
			if result != nil {
				result = fmt.Errorf("stop requested for scheduled task %q, restart unconfirmed: %w", recovery.ScheduledTaskName, result)
			}
		}()
		deadline := time.NewTimer(15 * time.Second)
		defer deadline.Stop()
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for state == taskStateRunning {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-deadline.C:
				return fmt.Errorf("scheduled task %q did not stop", recovery.ScheduledTaskName)
			case <-ticker.C:
				if err := ctx.Err(); err != nil {
					return err
				}
				state, err = task.State()
				if err != nil {
					return fmt.Errorf("read scheduled task %q state after stop: %w", recovery.ScheduledTaskName, err)
				}
			}
		}
	}
	if state != taskStateReady {
		return fmt.Errorf("scheduled task %q is not ready (state %d)", recovery.ScheduledTaskName, state)
	}
	if err := verify(false); err != nil {
		return err
	}
	if stopped, err := recovery.StopGuard.stopped(recovery.ExecutablePath); err != nil {
		return err
	} else if stopped {
		return errors.New("stop reported before task launch")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := task.Run(); err != nil {
		return fmt.Errorf("start scheduled task %q: %w", recovery.ScheduledTaskName, err)
	}
	return nil
}
