package watchdog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"
)

type Observation struct {
	Stopped        bool
	Healthy        bool
	RepairRequired bool
	Detail         string
	Data           map[string]any
}

type Observer interface {
	Observe(context.Context, Target) (Observation, error)
}

type Recoverer interface {
	RestartScheduledTask(context.Context, RecoveryRequest) error
}

type StatusSink interface {
	Write(Status) error
}

type Clock interface {
	Now() time.Time
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now().UTC() }

type Engine struct {
	config        Config
	observer      Observer
	recoverer     Recoverer
	sink          StatusSink
	logger        *slog.Logger
	clock         Clock
	startedAt     time.Time
	cycleStarted  time.Time
	lastCompleted time.Time
	lastProgress  time.Time
	cycleObserver Observer
	ordered       []Target
	targets       map[string]*targetRuntime
}

type targetRuntime struct {
	status            TargetStatus
	restartAttempts   []time.Time
	startupDeadline   time.Time
	bootstrapped      bool
	circuitOpenLogged bool
	pending           *pendingRecovery
	failures          failureSeries
	identityRejection string
}

func NewEngine(config Config, observer Observer, recoverer Recoverer, sink StatusSink, logger *slog.Logger) (*Engine, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	if observer == nil || recoverer == nil || sink == nil || logger == nil {
		return nil, errors.New("watchdog observer, recoverer, status sink, and logger are required")
	}
	ordered, err := config.StartupOrder()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	engine := &Engine{
		config: config, observer: observer, recoverer: recoverer, sink: sink, logger: logger,
		clock: realClock{}, startedAt: now, ordered: ordered, targets: make(map[string]*targetRuntime, len(config.Targets)),
	}
	for _, target := range config.Targets {
		engine.targets[target.ID] = &targetRuntime{status: TargetStatus{ID: target.ID, State: StatePending}}
	}
	return engine, nil
}

func (e *Engine) Run(ctx context.Context) (result error) {
	ctx, cancel := context.WithCancel(ctx)
	defer func() {
		cancel()
		// Never wait on a blocked COM call during shutdown or retry a
		// mutation whose outcome cannot be established.
		interrupted := false
		for _, target := range e.ordered {
			rt := e.targets[target.ID]
			rt.failures.finish(e.logger, target.ID)
			if rt.pending == nil {
				continue
			}
			interrupted = true
			rt.pending.cancel()
			e.pollRecovery(target)
		}
		if interrupted && result == nil {
			result = e.sink.Write(e.snapshot(StateStopped, e.cycleStarted, e.lastCompleted))
		}
		if result != nil {
			e.logger.Error("watchdog_stopped_on_error", "error", result)
		}
	}()
	ticker := time.NewTicker(time.Duration(e.config.CheckIntervalMS) * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := e.cycle(ctx, false); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Cycle is the single-pass diagnostic used by --once. Wait for each
// dispatched result up to its configured deadline before exiting.
func (e *Engine) Cycle(ctx context.Context) error {
	return e.cycle(ctx, true)
}

func (e *Engine) cycle(ctx context.Context, once bool) error {
	cycleStarted := e.clock.Now()
	e.cycleStarted = cycleStarted
	e.lastProgress = cycleStarted
	e.cycleObserver = nil
	if e.lastCompleted.IsZero() {
		if err := e.progress(); err != nil {
			return err
		}
	}
	for _, target := range e.ordered {
		if err := ctx.Err(); err != nil {
			return nil
		}
		rt := e.targets[target.ID]
		before := rt.status
		if err := e.observeTarget(ctx, target, once); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
		if before.State != rt.status.State || before.Detail != rt.status.Detail || before.ObservationAlert != rt.status.ObservationAlert ||
			observedPID(before) != observedPID(rt.status) || e.clock.Now().Sub(e.lastProgress) >= progressInterval {
			if err := e.progress(); err != nil {
				return err
			}
		}
	}
	completed := e.clock.Now()
	e.lastCompleted = completed
	if err := e.sink.Write(e.snapshot(StateIdle, cycleStarted, completed)); err != nil {
		return fmt.Errorf("write watchdog completed state: %w", err)
	}
	return nil
}

func (e *Engine) observeTarget(ctx context.Context, target Target, once bool) error {
	runtime := e.targets[target.ID]
	if runtime.pending != nil {
		e.cycleObserver = nil
		if !e.pollRecovery(target) {
			return nil
		}
	}
	now := e.clock.Now()
	if !runtime.bootstrapped && runtime.startupDeadline.IsZero() && e.blockOnDependencies(target) {
		return nil
	}
	observation, err, publishErr := e.probe(ctx, target)
	if publishErr != nil {
		return publishErr
	}
	if ctx.Err() != nil {
		return nil
	}
	runtime.status.LastObservedAt = timePointer(now)
	runtime.status.LastObservationDurationMS = e.clock.Now().Sub(now).Milliseconds()
	if err != nil {
		runtime.status.State = StateObservationFailed
		runtime.status.Detail = err.Error()
		runtime.status.Observation = nil
		runtime.status.ConsecutiveFailures = 0
		runtime.status.ObservationErrors++
		runtime.status.ConsecutiveObservationErrors++
		if runtime.failures.record(e.logger, target.ID, "observation", err.Error(), now) {
			e.logger.Error("watchdog_observation_failed", "target_id", target.ID, "error", err,
				"duration_ms", runtime.status.LastObservationDurationMS)
		}
		if !runtime.status.ObservationAlert && runtime.status.ConsecutiveObservationErrors >= uint64(target.FailureThreshold) {
			runtime.status.ObservationAlert = true
			e.logger.Error("watchdog_observation_alert", "target_id", target.ID, "error", err,
				"consecutive_errors", runtime.status.ConsecutiveObservationErrors, "threshold", target.FailureThreshold)
		}
		return nil
	}
	if runtime.status.ObservationAlert {
		e.logger.Info("watchdog_observation_alert_cleared", "target_id", target.ID,
			"consecutive_errors", runtime.status.ConsecutiveObservationErrors)
	}
	runtime.status.ConsecutiveObservationErrors = 0
	runtime.status.ObservationAlert = false
	runtime.status.Observation = observation.Data
	if observation.Stopped {
		runtime.failures.finish(e.logger, target.ID)
		runtime.status.State = StateStopped
		runtime.status.Detail = observation.Detail
		runtime.status.ConsecutiveFailures = 0
		runtime.startupDeadline = time.Time{}
		runtime.status.StartupDeadline = nil
		return nil
	}
	if observation.RepairRequired {
		runtime.failures.finish(e.logger, target.ID)
		// A deterministic data error survives a restart. Leave the consumer
		// available for investigation and keep observing it without mutation.
		if runtime.status.State != StateRepairRequired || runtime.status.Detail != observation.Detail {
			e.logger.Error("watchdog_target_repair_required", "target_id", target.ID, "detail", observation.Detail, "observation", observation.Data)
		}
		runtime.status.State = StateRepairRequired
		runtime.status.Detail = observation.Detail
		runtime.status.ConsecutiveFailures = 0
		return nil
	}
	if observation.Healthy {
		runtime.failures.finish(e.logger, target.ID)
		if runtime.status.State != StateHealthy {
			e.logger.Info("watchdog_target_healthy", "target_id", target.ID, "detail", observation.Detail,
				"duration_ms", runtime.status.LastObservationDurationMS, "observation", observation.Data)
		}
		runtime.status.State = StateHealthy
		runtime.identityRejection = ""
		runtime.status.Detail = observation.Detail
		runtime.status.ConsecutiveFailures = 0
		if !runtime.bootstrapped {
			// The first confirmed readiness ends the bounded bootstrap window.
			// Later healthy cycles must not forgive steady-state restart loops.
			runtime.restartAttempts = nil
			runtime.bootstrapped = true
		}
		runtime.startupDeadline = time.Time{}
		runtime.status.StartupDeadline = nil
		runtime.circuitOpenLogged = false
		return nil
	}
	now = e.clock.Now()
	if runtime.identityRejection != "" {
		runtime.status.State = StateRepairRequired
		runtime.status.Detail = runtime.identityRejection
		return nil
	}
	if now.Before(runtime.startupDeadline) {
		runtime.status.State = StateGrace
		runtime.status.Detail = "initializing within configured startup budget: " + observation.Detail
		return nil
	}
	runtime.status.ConsecutiveFailures++
	runtime.status.State = StateUnhealthy
	runtime.status.Detail = observation.Detail
	threshold := target.FailureThreshold
	if !runtime.bootstrapped {
		threshold = 1
	}
	if runtime.failures.record(e.logger, target.ID, "unhealthy", failureCause(observation), now) {
		e.logger.Warn("watchdog_target_unhealthy", "target_id", target.ID, "detail", observation.Detail,
			"consecutive_failures", runtime.status.ConsecutiveFailures, "failure_threshold", threshold,
			"bootstrap", !runtime.bootstrapped, "duration_ms", runtime.status.LastObservationDurationMS,
			"observation", observation.Data)
	}
	if runtime.status.ConsecutiveFailures < threshold {
		return nil
	}
	if e.blockOnDependencies(target) {
		return nil
	}

	windowStart := now.Add(-time.Duration(target.Recovery.AttemptWindowMS) * time.Millisecond)
	attempts := runtime.restartAttempts[:0]
	for _, attempt := range runtime.restartAttempts {
		if !attempt.Before(windowStart) {
			attempts = append(attempts, attempt)
		}
	}
	runtime.restartAttempts = attempts
	if len(attempts) >= int(target.Recovery.MaxAttempts) {
		runtime.status.State = StateCircuitOpen
		runtime.status.Detail = "configured recovery attempt budget exhausted"
		if !runtime.circuitOpenLogged {
			e.logger.Error("watchdog_recovery_budget_exhausted", "target_id", target.ID,
				"attempts", len(attempts), "window_ms", target.Recovery.AttemptWindowMS)
			runtime.circuitOpenLogged = true
		}
		return nil
	}
	runtime.circuitOpenLogged = false
	if len(attempts) > 0 {
		nextAttempt := attempts[len(attempts)-1].Add(time.Duration(target.Recovery.BackoffMS) * time.Millisecond)
		if now.Before(nextAttempt) {
			runtime.status.State = StateBackoff
			runtime.status.Detail = "waiting for configured recovery backoff"
			return nil
		}
	}

	runtime.status.State = StateRecovering
	runtime.status.Detail = "restarting exact configured Scheduled Task"
	if err := e.progress(); err != nil {
		return fmt.Errorf("write watchdog recovery state: %w", err)
	}
	e.cycleObserver = nil
	recoveryStarted := e.clock.Now()
	e.logger.Warn("watchdog_recovery_started", "target_id", target.ID,
		"scheduled_task", target.Recovery.ScheduledTaskName, "attempt", runtime.status.RestartAttempts+1, "bootstrap", !runtime.bootstrapped,
		"observation", runtime.status.Observation)
	if ctx.Err() != nil {
		return nil
	}
	runtime.restartAttempts = append(runtime.restartAttempts, now)
	runtime.status.RestartAttempts++
	if !runtime.bootstrapped {
		runtime.status.BootstrapAttempts++
	}
	runtime.status.LastRecoveryAt = timePointer(recoveryStarted)
	p := &pendingRecovery{started: recoveryStarted, done: make(chan recoveryResult, 1)}
	p.ctx, p.cancel = context.WithTimeout(ctx, time.Duration(target.Recovery.ActionTimeoutMS)*time.Millisecond)
	runtime.pending = p
	request := RecoveryRequest{StopGuard: target.StopGuard, RecoveryConfig: target.Recovery, ExecutablePath: target.Probes[0].ExecutablePath,
		RequireInteractiveSession: *target.Probes[0].RequireInteractiveSession, ObservedPID: observedPID(runtime.status)}
	go func() {
		err := e.recoverer.RestartScheduledTask(p.ctx, request)
		p.done <- recoveryResult{err: err, at: e.clock.Now()}
	}()
	if once {
		select {
		case result := <-p.done:
			e.finishRecovery(target, result)
		case <-p.ctx.Done():
			e.pollRecovery(target)
		}
	}
	return nil
}

func (e *Engine) blockOnDependencies(target Target) bool {
	var blocked []string
	for _, dependency := range target.StartAfterHealthy {
		if e.targets[dependency].status.State != StateHealthy {
			blocked = append(blocked, dependency)
		}
	}
	if len(blocked) == 0 {
		return false
	}
	runtime := e.targets[target.ID]
	runtime.status.State = StateBlocked
	runtime.status.Detail = "waiting for healthy startup targets: " + strings.Join(blocked, ", ")
	return true
}

func (e *Engine) snapshot(state string, cycleStarted, cycleCompleted time.Time) Status {
	targets := make([]TargetStatus, 0, len(e.targets))
	for _, runtime := range e.targets {
		targets = append(targets, runtime.status)
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].ID < targets[j].ID })
	return Status{
		SchemaVersion: SchemaVersion,
		Watchdog: WatchdogStatus{
			PID: osGetpid(), StartedAt: e.startedAt, State: state,
			LastCycleStartedAt: cycleStarted, LastCycleCompletedAt: optionalTimePointer(cycleCompleted),
		},
		Targets: targets,
	}
}

func timePointer(value time.Time) *time.Time {
	copy := value
	return &copy
}

func optionalTimePointer(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	return timePointer(value)
}
