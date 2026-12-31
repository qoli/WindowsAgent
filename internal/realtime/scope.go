package realtime

import (
	"errors"
	"slices"
	"strings"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/videocapture"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

var (
	ErrScope      = errors.New("REALTIME_INVALID_SCOPE")
	ErrBinding    = errors.New("REALTIME_BINDING_CHANGED")
	ErrNotAllowed = errors.New("REALTIME_FOREGROUND_NOT_ALLOWED")
	ErrDisplay    = errors.New("REALTIME_DISPLAY_CHANGED")
	ErrBudget     = errors.New("REALTIME_INPUT_BUDGET")
	ErrRepeat     = errors.New("REALTIME_REPEAT_LIMIT")
	ErrStale      = errors.New("REALTIME_STALE_GUARD")
	ErrVeto       = errors.New("REALTIME_INPUT_NOT_PERMITTED")
)

type Target struct {
	Executable string `json:"executable"`
	PID        uint32 `json:"pid,omitempty"`
	Path       string `json:"path,omitempty"`
	Generation string `json:"generation,omitempty"`
}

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
func (r Rect) intersects(b Rect) bool {
	return r.Left < b.Right && b.Left < r.Right && r.Top < b.Bottom && b.Top < r.Bottom
}
func (r Rect) valid() bool { return r.Left >= 0 && r.Top >= 0 && r.Right > r.Left && r.Bottom > r.Top }

type Scope struct {
	Foregrounds    []Target                  `json:"foregrounds"`
	Operations     []Operation               `json:"operations,omitempty"`
	FullScreen     bool                      `json:"fullScreen,omitempty"`
	Region         *Rect                     `json:"region,omitempty"`
	Motion         *Rect                     `json:"motionRegion,omitempty"`
	Keyboard       *KeyboardScope            `json:"keyboard,omitempty"`
	ModifiedClicks []windowsinput.ClickChord `json:"modifiedClicks,omitempty"`
}

type Limits struct {
	Decisions int `json:"decisions"`
	Actions   int `json:"actions"`
	Repeat    int `json:"repeat"`
	Seconds   int `json:"seconds"`
	MaxAgeMS  int `json:"maxAgeMs"`
}

type Config struct {
	Task   Task   `json:"task"`
	Scope  Scope  `json:"scope"`
	Limits Limits `json:"limits"`
}

func (c Config) Validate() error {
	if err := c.Task.validate(); err != nil {
		return err
	}
	s, l := c.Scope, c.Limits
	if l.Decisions < 1 || l.Decisions > 40 || l.Actions < 0 || l.Actions > 20 || l.Repeat < 1 ||
		l.Seconds < 1 || l.Seconds > 900 || l.MaxAgeMS < 1 || l.MaxAgeMS > 5000 ||
		len(s.Foregrounds) == 0 || (len(s.Operations) > 0) != (l.Actions > 0) {
		return ErrScope
	}
	for i, a := range s.Foregrounds {
		name := a.Executable
		if len(name) <= 4 || !strings.HasSuffix(strings.ToLower(name), ".exe") || strings.TrimSpace(name) != name || strings.ContainsAny(name, `/\:*?"<>|`) || strings.IndexFunc(name, func(r rune) bool { return r < 32 }) >= 0 ||
			a.Generation != "" && !ruleinventory.ValidHash(a.Generation) {
			return ErrScope
		}
		if a.Path != "" {
			id := foreground.Identity{ProcessID: 1, ExecutableName: name, ExecutablePath: a.Path}
			if id.Validate() != nil {
				return ErrScope
			}
		}
		for _, prev := range s.Foregrounds[:i] {
			if strings.EqualFold(prev.Executable, name) {
				return ErrScope
			}
		}
	}
	for i, op := range s.Operations {
		if !op.input() || slices.Contains(s.Operations[:i], op) {
			return ErrScope
		}
	}
	if (s.Keyboard != nil) != slices.ContainsFunc(s.Operations, Operation.Keyboard) ||
		s.Keyboard != nil && !s.Keyboard.valid(s.Operations) || !s.validModifiedClicks() {
		return ErrScope
	}
	if (s.Keyboard != nil || len(s.ModifiedClicks) > 0) && len(s.inputPolicy())+len(c.Task.Goal)+len(c.Task.Guide) > 6144 {
		return ErrScope
	}
	if (s.Region != nil || s.FullScreen) != slices.ContainsFunc(s.Operations, Operation.Pointer) || s.Region != nil && (s.FullScreen || !s.Region.valid()) {
		return ErrScope
	}
	if s.Motion != nil && (!s.Motion.valid() || s.Region == nil || s.Motion.intersects(*s.Region)) {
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

type binding struct {
	Identity                 foreground.Identity
	Status, Rule, Generation string
}

type display struct {
	name          string
	width, height int
	hdr           bool
}

// Only the producer calls observe. Keep first-seen bindings for *all*
// authorized executables, including when A -> B -> A is faster than a turn.
type bindings struct {
	scope   Scope
	seen    map[string]binding
	display display
}

func (b *bindings) observe(h evidencepull.Header) error {
	s := h.Source
	if s == nil || s.Epoch == 0 || identity(h).Validate() != nil || s.RuleError != "" || h.ForegroundError != "" {
		return ErrBinding
	}
	if h.Width < 1 || h.Height < 1 || h.Width > videocapture.MaxNativePixels/h.Height || s.Monitor == "" {
		return ErrDisplay
	}
	d := display{s.Monitor, h.Width, h.Height, s.HDR}
	if b.display.name != "" && b.display != d {
		return ErrDisplay
	}
	for _, rect := range []*Rect{b.scope.Region, b.scope.Motion} {
		if rect != nil && (rect.Right > h.Width || rect.Bottom > h.Height) {
			return ErrDisplay
		}
	}
	idx := slices.IndexFunc(b.scope.Foregrounds, func(t Target) bool { return strings.EqualFold(t.Executable, h.ForegroundExecutable) })
	if idx < 0 || b.seen == nil && idx != 0 {
		return ErrNotAllowed
	}
	target := b.scope.Foregrounds[idx]
	if target.PID != 0 && target.PID != s.PID || target.Path != "" && !strings.EqualFold(target.Path, h.ForegroundPath) || target.Generation != "" && target.Generation != s.Generation {
		return ErrBinding
	}
	if !(s.RuleStatus == "unmatched" && s.RuleID == "" && s.Generation == "" ||
		s.RuleStatus == "matched" && strings.EqualFold(s.RuleID, h.ForegroundExecutable) && ruleinventory.ValidHash(s.Generation)) {
		return ErrBinding
	}
	now := binding{identity(h), s.RuleStatus, s.RuleID, s.Generation}
	if b.seen == nil {
		b.seen = make(map[string]binding)
	}
	if first, ok := b.seen[target.Executable]; ok && first != now {
		return ErrBinding
	}
	b.seen[target.Executable] = now
	b.display = d
	return nil
}
