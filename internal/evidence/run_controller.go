package evidence

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencestream"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

const (
	DefaultRunDurationSeconds uint32 = 20 * 60
	MaxRunDurationSeconds     uint32 = 60 * 60
	maxRetainedRunStatuses           = 64

	RunIdle      = "idle"
	RunStarting  = "starting"
	RunRecording = "recording"
	RunStopping  = "stopping"
	RunCompleted = "completed"
	RunFailed    = "failed"
)

var (
	ErrRunEnded        = errors.New("evidence run is no longer acquiring")
	ErrRunActive       = errors.New("evidence recording run is already active")
	ErrRunNotFound     = errors.New("evidence recording run was not found")
	ErrRateInvalid     = errors.New("recordingFps must be an integer between 1 and 30")
	ErrHistoryInvalid  = errors.New("historyFps and historySeconds must be specified together, between 1–30 FPS and 1–10 seconds, at most 150 frames")
	ErrDurationInvalid = errors.New("evidence recording durationSeconds must be an integer between 1 and 3600")
)

type RunRequest struct {
	RecordingFPS    *uint32 `json:"recordingFps,omitempty"`
	HistoryFPS      *uint32 `json:"historyFps,omitempty"`
	HistorySeconds  *uint32 `json:"historySeconds,omitempty"`
	DurationSeconds *uint32 `json:"durationSeconds,omitempty"`
}

type RunStatus struct {
	evidencestream.Stats
	EventSyncHz            int        `json:"eventSyncHz"`
	RecordingFPS           int        `json:"recordingFps"`
	HistoryFPS             int        `json:"historyFps"`
	HistorySeconds         int        `json:"historySeconds"`
	EventFrames            uint64     `json:"eventFrames"`
	EventGaps              uint64     `json:"eventGaps"`
	DelayedFrames          uint64     `json:"delayedFrames"`
	State                  string     `json:"state"`
	RunID                  string     `json:"runId,omitempty"`
	Finite                 bool       `json:"finite"`
	DefaultDurationSeconds uint32     `json:"defaultDurationSeconds"`
	MaxDurationSeconds     uint32     `json:"maxDurationSeconds"`
	DurationSeconds        uint32     `json:"durationSeconds,omitempty"`
	RequestedAt            *time.Time `json:"requestedAt,omitempty"`
	StartedAt              *time.Time `json:"startedAt,omitempty"`
	EndsAt                 *time.Time `json:"endsAt,omitempty"`
	StopRequestedAt        *time.Time `json:"stopRequestedAt,omitempty"`
	CompletedAt            *time.Time `json:"completedAt,omitempty"`
	UpdatedAt              time.Time  `json:"updatedAt"`
	LastScheduledAt        *time.Time `json:"lastScheduledAt,omitempty"`
	Frames                 uint64     `json:"frames"`
	Gaps                   uint64     `json:"gaps"`
	TapFailures            uint64     `json:"tapFailures"`
	LastError              string     `json:"lastError,omitempty"`
	LastTapError           string     `json:"lastTapError,omitempty"`
}

type RunController struct {
	hub         *evidencestream.Hub
	mu          sync.Mutex
	closed      bool
	root        context.Context
	acquisition context.Context
	recorder    Recorder
	now         func() time.Time
	newID       func() (string, error)
	current     string
	latest      RunStatus
	runs        map[string]RunStatus
	order       []string
	stopCapture context.CancelCauseFunc
	cancel      context.CancelFunc
	done        chan struct{}
}

func NewRunController(root context.Context, recorder Recorder) (*RunController, error) {
	if root == nil {
		return nil, errors.New("evidence run controller context is required")
	}
	if err := recorder.Validate(); err != nil {
		return nil, err
	}
	now := time.Now
	idle := baseRunStatus(RunIdle, now().UTC())
	idle.RecordingFPS = int(recorder.Config.Recording.FramesPerSecond)
	return &RunController{
		root: root, recorder: recorder, now: now, newID: newRunIdentity,
		latest: idle, runs: make(map[string]RunStatus),
	}, nil
}

func (c *RunController) Start(request RunRequest) (RunStatus, error) {
	durationSeconds, err := resolveRunDuration(request)
	if err != nil {
		return c.Status(), err
	}

	fps := int(c.recorder.Config.Recording.FramesPerSecond)
	if request.RecordingFPS != nil {
		fps = int(*request.RecordingFPS)
	}
	if !videocapture.ValidFPS(fps) {
		return c.Status(), ErrRateInvalid
	}
	var historyFPS, seconds int
	if request.HistoryFPS != nil || request.HistorySeconds != nil {
		if request.HistoryFPS == nil || request.HistorySeconds == nil {
			return c.Status(), ErrHistoryInvalid
		}
		historyFPS, seconds = int(*request.HistoryFPS), int(*request.HistorySeconds)
		if !videocapture.ValidFPS(historyFPS) || seconds < 1 || seconds > evidencestream.MaxHistorySeconds || seconds*historyFPS > evidencestream.MaxHistoryFrames {
			return c.Status(), ErrHistoryInvalid
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.root.Err() != nil {
		return c.latest, errors.New("evidence run controller is closed")
	}
	if c.latest.State == RunStarting || c.latest.State == RunRecording || c.latest.State == RunStopping {
		return c.currentStatus(), ErrRunActive
	}
	runID, err := c.newID()
	if err != nil {
		return c.latest, err
	}
	requestedAt := c.now().UTC()
	endsAt := requestedAt.Add(time.Duration(durationSeconds) * time.Second)
	// Stop acquisition at endsAt, but allow already sampled slots to finish
	// writing under a bounded deadline. Explicit shutdown still cancels both.
	commitContext, stopWrites := context.WithDeadline(c.root, endsAt.Add(30*time.Second))
	deadlineContext, stopDeadline := context.WithDeadline(commitContext, endsAt)
	runContext, stopCapture := context.WithCancelCause(deadlineContext)
	c.acquisition = runContext
	c.stopCapture = func(cause error) {
		stopCapture(cause)
		// Bound the drain relative to this stop, even on an hour-long run.
		timer := time.AfterFunc(30*time.Second, stopWrites)
		context.AfterFunc(commitContext, func() { timer.Stop() })
	}
	cancel := func() { stopDeadline(); stopWrites() }
	done := make(chan struct{})
	status := baseRunStatus(RunStarting, requestedAt)
	status.RunID = runID
	status.RecordingFPS, status.HistoryFPS, status.HistorySeconds = fps, historyFPS, seconds
	if c.hub != nil {
		c.hub.Expire()
	}
	c.hub = evidencestream.New(runID, seconds*historyFPS)
	status.DurationSeconds = durationSeconds
	status.RequestedAt = timePointer(requestedAt)
	status.EndsAt = timePointer(endsAt)
	c.current, c.latest, c.cancel, c.done = runID, status, cancel, done
	c.rememberLocked(status)

	recorder := c.recorder
	recorder.runID, recorder.historyFPS, recorder.hub = runID, historyFPS, c.hub
	recorder.Config.Recording.FramesPerSecond = uint32(fps)
	baseLifecycle := recorder.Lifecycle
	recorder.Lifecycle = &runLifecycle{
		delegate: baseLifecycle,
		started: func() {
			c.update(runID, func(current *RunStatus) {
				if current.State == RunStarting {
					current.State = RunRecording
				}
				current.StartedAt = timePointer(c.now().UTC())
			})
		},
	}
	// An empty second is a gap only after its final recording slot has
	// passed, or the run has drained. Never revise a published event.
	var eventPending bool
	baseCommitted := recorder.OnCommitted
	recorder.OnCommitted = func(record Record) {
		c.update(runID, func(current *RunStatus) {
			if record.ScheduledAt.Nanosecond() == 0 {
				if eventPending {
					current.EventGaps++
				}
				eventPending = true
			}
			current.LastScheduledAt = timePointer(record.ScheduledAt)
			if record.Kind == "frame" {
				current.Frames++
				if record.Source != nil && record.Source.FirstMiss != nil {
					current.DelayedFrames++
				}
				if record.EventAt != nil {
					eventPending = false
					current.EventFrames++
				}
			} else {
				current.Gaps++
				if record.Gap != nil {
					current.LastError = record.Gap.Error
				}
			}
		})
		if baseCommitted != nil {
			baseCommitted(record)
		}
	}
	baseTapFailed := recorder.OnTapFailed
	recorder.OnTapFailed = func(cause error) {
		c.update(runID, func(current *RunStatus) {
			current.TapFailures++
			current.LastTapError = cause.Error()
		})
		if baseTapFailed != nil {
			baseTapFailed(cause)
		}
	}

	go func() {
		defer close(done)
		runErr := recorder.run(runContext, commitContext)
		if historyFPS != 0 {
			time.AfterFunc(30*time.Second, recorder.hub.Expire)
		}
		cancel()
		c.update(runID, func(current *RunStatus) {
			if eventPending {
				current.EventGaps++
			}
			current.Stats = recorder.hub.Stats()
			current.CompletedAt = timePointer(c.now().UTC())
			if runErr != nil {
				current.State = RunFailed
				current.LastError = runErr.Error()
				return
			}
			current.State = RunCompleted
		})
	}()
	return status, nil
}

// earlyStop cuts off new slots without canceling the independent commit context.
type earlyStop struct{ at time.Time }

func (*earlyStop) Error() string { return "evidence acquisition stopped by request" }

// Stop targets one exact run. A repeated request is a read of that same
// stop, even when a later run has since started.
func (c *RunController) Stop(runID string) (RunStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	status, ok := c.runs[runID]
	if !ok {
		return RunStatus{}, ErrRunNotFound
	}
	if runID == c.current {
		status = c.currentStatus()
	}
	if status.StopRequestedAt != nil {
		return status, nil
	}
	now := c.now().UTC()
	if c.current != runID || (status.State != RunStarting && status.State != RunRecording) ||
		c.closed || c.root.Err() != nil || !now.Before(*status.EndsAt) {
		return status, ErrRunEnded
	}
	status.State = RunStopping
	status.StopRequestedAt = timePointer(now)
	status.UpdatedAt = now
	c.runs[runID], c.latest = status, status
	c.stopCapture(&earlyStop{at: now})
	return status, nil
}

func (c *RunController) Status() RunStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.currentStatus()
}

// Called with c.mu held. The capture thread does not take c.mu to publish.
func (c *RunController) currentStatus() RunStatus {
	status := c.latest
	if c.hub != nil {
		status.Stats = c.hub.Stats()
	}
	return status
}

func (c *RunController) Subscribe(runID string, fps int) (*evidencestream.Subscription, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkAcquiringLocked(runID); err != nil {
		return nil, err
	}
	return c.hub.Subscribe(fps)
}

// Acquisition returns a cancellation signal for this exact run. Its lifetime
// ends at stop or deadline, independently of archive finalization.
func (c *RunController) Acquisition(runID string) (context.Context, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkAcquiringLocked(runID); err != nil {
		return nil, err
	}
	return c.acquisition, nil
}

func (c *RunController) checkAcquiringLocked(runID string) error {
	if _, ok := c.runs[runID]; !ok {
		return ErrRunNotFound
	}
	if c.closed || runID != c.current || c.latest.State != RunRecording || c.acquisition.Err() != nil || !c.now().Before(*c.latest.EndsAt) {
		return ErrRunEnded
	}
	return nil
}

func (c *RunController) History(runID string) ([]evidencestream.Packet, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.runs[runID]; !ok {
		return nil, ErrRunNotFound
	}
	if runID != c.current {
		return nil, evidencestream.ErrNoHistory
	}
	return c.hub.History()
}

func (c *RunController) RunStatus(runID string) (RunStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	status, ok := c.runs[runID]
	if !ok {
		return RunStatus{}, ErrRunNotFound
	}
	if runID == c.current {
		return c.currentStatus(), nil
	}
	return status, nil
}

func (c *RunController) Close() {
	c.mu.Lock()
	c.closed = true
	c.cancelCurrentLocked()
	done := c.done
	hub := c.hub
	c.mu.Unlock()
	if done != nil {
		<-done
	}
	if hub != nil {
		hub.Expire()
	}
}

func (c *RunController) update(runID string, change func(*RunStatus)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	status, ok := c.runs[runID]
	if !ok {
		return
	}
	change(&status)
	status.UpdatedAt = c.now().UTC()
	c.runs[runID] = status
	if c.current == runID {
		c.latest = status
	}
}

func (c *RunController) rememberLocked(status RunStatus) {
	c.runs[status.RunID] = status
	c.order = append(c.order, status.RunID)
	if len(c.order) <= maxRetainedRunStatuses {
		return
	}
	oldest := c.order[0]
	c.order = c.order[1:]
	delete(c.runs, oldest)
}

func (c *RunController) cancelCurrentLocked() {
	if c.cancel != nil {
		c.cancel()
	}
}

func resolveRunDuration(request RunRequest) (uint32, error) {
	if request.DurationSeconds == nil {
		return DefaultRunDurationSeconds, nil
	}
	if *request.DurationSeconds < 1 || *request.DurationSeconds > MaxRunDurationSeconds {
		return 0, ErrDurationInvalid
	}
	return *request.DurationSeconds, nil
}

func baseRunStatus(state string, at time.Time) RunStatus {
	return RunStatus{
		State: state, Finite: true, EventSyncHz: 1, DefaultDurationSeconds: DefaultRunDurationSeconds,
		MaxDurationSeconds: MaxRunDurationSeconds, UpdatedAt: at,
	}
}

func timePointer(value time.Time) *time.Time {
	copy := value
	return &copy
}

func newRunIdentity() (string, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("create evidence run identity: %w", err)
	}
	return "evr_" + hex.EncodeToString(random), nil
}

type runLifecycle struct {
	delegate videocapture.Lifecycle
	started  func()
}

func (l *runLifecycle) Start() error {
	if err := l.delegate.Start(); err != nil {
		return err
	}
	l.started()
	return nil
}

func (l *runLifecycle) Stop() { l.delegate.Stop() }
