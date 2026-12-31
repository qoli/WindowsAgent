// Package videocapture defines the persistent sampled-frame stream seam used
// by PC-side video recorders. It does not define request-driven screenshots.
package videocapture

import (
	"context"
	"errors"
	"time"

	"github.com/qoli/WindowsAgent/internal/foreground"
)

const MaxNativePixels = 4096 * 2160

const PixelFormatBGRX32BottomUp = "bgrx32-bottom-up"

// Source is the physical observation, distinct from a consumer's scheduled slot.
// SystemRelativeTime is the compositor timestamp in 100 ns units on the PC.
type Source struct {
	FirstMiss          *CaptureMiss `json:"firstMiss,omitempty"`
	DispatchUs         int64        `json:"dispatchUs"`
	ScaleMapUs         int64        `json:"scaledMapUs"`
	NativeMapUs        int64        `json:"nativeMapUs"`
	RuleUs             int64        `json:"ruleUs"`
	ReadyAt            time.Time    `json:"readyAt"`
	StartedAt          time.Time    `json:"startedAt"`
	WaitUs             int64        `json:"waitUs"`
	ReadbackUs         int64        `json:"readbackUs"`
	ConvertUs          int64        `json:"convertUs"`
	CaptureSlot        time.Time    `json:"captureSlot"`
	SystemRelativeTime int64        `json:"systemRelative100ns"`
	Monitor            string       `json:"monitor"`
	Width              int          `json:"width"`
	Height             int          `json:"height"`
	HDR                bool         `json:"hdr"`
	PID                uint32       `json:"pid,omitempty"`
	Epoch              uint64       `json:"foregroundEpoch"`
	RuleStatus         string       `json:"ruleStatus,omitempty"`
	RuleID             string       `json:"ruleId,omitempty"`
	Generation         string       `json:"generation,omitempty"`
	RuleError          string       `json:"ruleError,omitempty"`
}

// CaptureMiss preserves the failed first acquisition when a later real
// source frame covers the same, slower recording interval.
type CaptureMiss struct {
	At    time.Time `json:"at"`
	Stage string    `json:"stage"`
	Error string    `json:"error"`
}

// All pixel slices are immutable after delivery. NativePixels is requested
// separately for live readers and is never retained by the recording queue.
type Frame struct {
	// CaptureStarted100ns is sampled before waiting for a live WGC frame.
	// Keep it separate from the wall clock and the archive manifest.
	CaptureStarted100ns  int64
	Source               *Source
	ForegroundPath       string
	NativePixels         []byte
	NativeError          string
	Sequence             uint64
	ScheduledAt          time.Time
	ObservedAt           time.Time
	ForegroundExecutable string
	ForegroundError      string
	Width                int
	Height               int
	PixelFormat          string
	Pixels               []byte
}

// A failed identity lookup must not erase a captured image.
const MaxForegroundError = 2048

func ValidForeground(executable, failure string) bool {
	return (executable == "") != (failure == "") && len(failure) <= MaxForegroundError
}

func (f Frame) validateMetadata() error {
	if f.Sequence == 0 || f.ScheduledAt.IsZero() || f.ScheduledAt.Location() != time.UTC {
		return errors.New("video frame identity or UTC slot is invalid")
	}
	if f.ObservedAt.IsZero() || !ValidForeground(f.ForegroundExecutable, f.ForegroundError) {
		return errors.New("video frame observation provenance is required")
	}
	if f.Width != 1920 || f.Height != 1080 || f.PixelFormat != PixelFormatBGRX32BottomUp {
		return errors.New("video frame must be 1920x1080 BGRX32 bottom-up")
	}
	return nil
}

func (f Frame) Validate() error {
	if err := f.validateMetadata(); err != nil {
		return err
	}
	if len(f.Pixels) != f.Width*f.Height*4 {
		return errors.New("video frame pixel length is invalid")
	}
	return nil
}

type Sample struct {
	// GapForeground is sampled independently at a missed acquisition.
	// It can establish continuity but never supplies pixels or a timestamp.
	GapForeground *foreground.Identity `json:"-"`
	RunID         string
	RecordingFPS  int
	ScheduledAt   time.Time
	Frame         *Frame
	Stage         string
	Err           error
}

func (s Sample) Validate() error { return s.validate(true) }

func (s Sample) ValidateCapture(t Tick) error {
	if !t.At.Equal(s.ScheduledAt) {
		return errors.New("capture sample and tick disagree")
	}
	return s.validate(t.NeedsVideo())
}

func (s Sample) validate(needVideo bool) error {
	if s.ScheduledAt.IsZero() || s.ScheduledAt.Location() != time.UTC {
		return errors.New("video sample UTC slot is invalid")
	}
	if s.Frame != nil {
		if s.Stage != "" || s.Err != nil || !s.Frame.ScheduledAt.Equal(s.ScheduledAt) {
			return errors.New("video frame sample is internally inconsistent")
		}
		if !needVideo {
			return s.Frame.validateMetadata()
		}
		return s.Frame.Validate()
	}
	if s.Stage == "" || s.Err == nil {
		return errors.New("video gap sample requires a stage and error")
	}
	return nil
}

type Consumer func(context.Context, Tick, Sample) error

// Lifecycle is activated only after the persistent capture session has
// started, and is deactivated before that session is released. Start failure
// is terminal so a recorder never runs without its declared lifecycle state.
type Lifecycle interface {
	Start() error
	Stop()
}

type Stream interface {
	Run(context.Context, Schedule, Lifecycle, Consumer) error
}
