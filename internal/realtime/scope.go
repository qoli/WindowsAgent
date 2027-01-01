package realtime

import (
	"errors"
	"slices"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/videocapture"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

var (
	ErrScope   = errors.New("REALTIME_INVALID_SCOPE")
	ErrBinding = errors.New("REALTIME_BINDING_CHANGED")
	ErrDisplay = errors.New("REALTIME_DISPLAY_CHANGED")
	ErrVeto    = errors.New("REALTIME_INPUT_NOT_PERMITTED")
)

// Rect uses top-down physical primary-screen coordinates and excludes
// the right and bottom edges.
type Rect struct {
	Left   int `json:"left"`
	Top    int `json:"top"`
	Right  int `json:"right"`
	Bottom int `json:"bottom"`
}

func (r Rect) contains(p Point) bool {
	return p.X >= r.Left && p.X < r.Right && p.Y >= r.Top && p.Y < r.Bottom
}
func (r Rect) valid() bool { return r.Left >= 0 && r.Top >= 0 && r.Right > r.Left && r.Bottom > r.Top }

// DesktopScope exposes the existing literal input adapters to an explicitly
// input-enabled guide. A supplied scope never inherits these permissions.
func DesktopScope() Scope {
	return Scope{Desktop: true, FullScreen: true, Operations: []Operation{Click, Right, Drag, Move, Press, Chord, Hold, Text}}
}

type Scope struct {
	Desktop        bool                      `json:"desktop,omitempty"`
	Operations     []Operation               `json:"operations,omitempty"`
	FullScreen     bool                      `json:"fullScreen,omitempty"`
	Region         *Rect                     `json:"region,omitempty"`
	Motion         *Rect                     `json:"motionRegion,omitempty"` // Legacy field, ignored.
	Keyboard       *KeyboardScope            `json:"keyboard,omitempty"`
	ModifiedClicks []windowsinput.ClickChord `json:"modifiedClicks,omitempty"`
}

type Limits struct {
	Decisions int `json:"decisions"`
	Actions   int `json:"actions"`
	Repeat    int `json:"repeat,omitempty"` // Legacy field, ignored.
	Seconds   int `json:"seconds"`
	MaxAgeMS  int `json:"maxAgeMs"`
}

type Config struct {
	Task           Task   `json:"task"`
	Scope          Scope  `json:"scope"`
	Limits         Limits `json:"limits"`
	DragDurationMS uint32 `json:"dragDurationMs,omitempty"`
}

const defaultDragDurationMS = 1000

// EffectiveDragDurationMS sets the travel time for the entire gesture.
// It never grants permission to use DRAG.
func (c Config) EffectiveDragDurationMS() uint32 {
	if c.DragDurationMS == 0 {
		return defaultDragDurationMS
	}
	return c.DragDurationMS
}

func (c Config) Validate() error {
	if err := c.Task.validate(); err != nil {
		return err
	}
	if !windowsinput.ValidDragDuration(time.Duration(c.EffectiveDragDurationMS()) * time.Millisecond) {
		return errors.New("dragDurationMs must be between 32 and 2000")
	}
	s, l := c.Scope, c.Limits
	if l.Decisions < 0 || l.Actions < 0 ||
		l.Seconds < 0 || int64(l.Seconds) > (1<<63-1)/1_000_000_000 || l.MaxAgeMS < 0 || l.MaxAgeMS > 5000 ||
		(len(s.Operations) > 0) != (l.Actions > 0) {
		return ErrScope
	}
	return s.validate()
}

func (s Scope) validate() error {
	for i, op := range s.Operations {
		if !op.input() || slices.Contains(s.Operations[:i], op) {
			return ErrScope
		}
	}
	if s.Desktop {
		if !slices.Equal(s.Operations, DesktopScope().Operations) || s.Keyboard != nil || s.ModifiedClicks != nil || !s.FullScreen {
			return ErrScope
		}
	} else if (s.Keyboard != nil) != slices.ContainsFunc(s.Operations, Operation.Keyboard) ||
		s.Keyboard != nil && !s.Keyboard.valid(s.Operations) || !s.validModifiedClicks() {
		return ErrScope
	}
	if (s.Region != nil || s.FullScreen) != slices.ContainsFunc(s.Operations, Operation.Pointer) || s.Region != nil && (s.FullScreen || !s.Region.valid()) {
		return ErrScope
	}
	return nil
}

func (s Scope) permit(op Operation, p Point, w, h int) bool {
	return op.Pointer() && slices.Contains(s.Operations, op) && p.X >= 0 && p.X < w && p.Y >= 0 && p.Y < h && (s.FullScreen || s.Region != nil && s.Region.contains(p))
}

func identity(h evidencepull.Header) foreground.Identity {
	return foreground.Identity{ProcessID: h.Source.PID, ExecutableName: h.ForegroundExecutable, ExecutablePath: h.ForegroundPath}
}

// Reader.Next already validates the frame and Rule metadata. Validate
// Windows identity only for a proposal about to use the host adapter.
func inputBinding(h evidencepull.Header) error {
	s := h.Source
	if s == nil || s.Epoch == 0 || identity(h).Validate() != nil || h.ForegroundError != "" {
		return ErrBinding
	}
	if h.Width < 1 || h.Height < 1 || h.Width > videocapture.MaxNativePixels/h.Height || s.Monitor == "" {
		return ErrDisplay
	}
	return nil
}

// A straight drag stays inside the rectangular grant when both endpoints do.
func (s Scope) permitProposal(p Proposal, w, h int) bool {
	return s.permitPointer(p.Decision, p.Point, w, h) && (p.Op != Drag || s.permit(Drag, p.To, w, h))
}

func (s Scope) hasPointer() bool { return slices.ContainsFunc(s.Operations, Operation.Pointer) }
