package watchdog

import (
	"context"
	"errors"
	"time"
)

// A COM call may outlive its deadline. Only the engine goroutine touches
// target state. Keep the slot occupied until the call actually returns.
type pendingRecovery struct {
	ctx      context.Context
	cancel   context.CancelFunc
	started  time.Time
	done     chan recoveryResult
	reported bool
}

type recoveryResult struct {
	at  time.Time
	err error
}

// Re-probe the target after a completed restart. A failure remains visible
// for this cycle. Any later retry must pass all probes and dependency checks.
func (e *Engine) pollRecovery(target Target) bool {
	rt := e.targets[target.ID]
	p := rt.pending
	select {
	case result := <-p.done:
		e.finishRecovery(target, result)
		return result.err == nil
	default:
		if p.ctx.Err() != nil && !p.reported {
			p.reported = true
			rt.status.State = StateRecoveryFailed
			rt.status.LastRecoveryDurationMS = e.clock.Now().Sub(p.started).Milliseconds()
			rt.status.Detail = "scheduled task restart interrupted, outcome unconfirmed, retry inhibited: " + p.ctx.Err().Error()
			e.logger.Error("watchdog_recovery_interrupted", "target_id", target.ID, "detail", rt.status.Detail, "duration_ms", rt.status.LastRecoveryDurationMS)
		}
		return false
	}
}

func (e *Engine) finishRecovery(target Target, result recoveryResult) {
	rt := e.targets[target.ID]
	p := rt.pending
	p.cancel()
	rt.pending = nil
	rt.status.LastRecoveryDurationMS = result.at.Sub(p.started).Milliseconds()
	if errors.Is(result.err, errTaskIdentity) {
		rt.status.State = StateRepairRequired
		rt.status.Detail = result.err.Error()
		rt.identityRejection = rt.status.Detail
		e.logger.Error("watchdog_recovery_identity_rejected", "target_id", target.ID, "error", result.err)
		return
	}
	if result.err != nil {
		rt.status.State = StateRecoveryFailed
		rt.status.Detail = result.err.Error()
		e.logger.Error("watchdog_recovery_failed", "target_id", target.ID, "error", result.err,
			"duration_ms", rt.status.LastRecoveryDurationMS)
		return
	}
	rt.status.State = StateGrace
	rt.status.Detail = "scheduled task restart completed; waiting for startup grace period"
	rt.status.ConsecutiveFailures = 0
	rt.startupDeadline = result.at.Add(time.Duration(target.Recovery.StartupGraceMS) * time.Millisecond)
	rt.status.StartupDeadline = timePointer(rt.startupDeadline)
	e.logger.Info("watchdog_recovery_completed", "target_id", target.ID,
		"scheduled_task", target.Recovery.ScheduledTaskName, "startup_grace_ms", target.Recovery.StartupGraceMS,
		"duration_ms", rt.status.LastRecoveryDurationMS, "startup_deadline", rt.startupDeadline)
}
