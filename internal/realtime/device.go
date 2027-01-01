package realtime

import (
	"context"
	"slices"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
)

// Input accepts literal operations only. A completed receipt proves delivery, not a GUI outcome.
type Input interface {
	Preflight(context.Context, evidencepull.Header, Operation) error
	Dispatch(context.Context, evidencepull.Header, Call, func(Submission) error) (Receipt, error)
	Close()
}

// Device attaches transport only. It never receives an engine, task or prompt.
type Device interface {
	Attach(context.Context, DeviceRequest) (*Connection, error)
}

type DeviceRequest struct {
	RunID     string
	FPS       int
	Input     bool
	Listening func()
	Record    Record
}

// DeviceInfo is safe to journal. No endpoint, credentials or native handles.
type DeviceInfo struct {
	Name       string      `json:"name"`
	Frames     string      `json:"frames"`
	Actions    string      `json:"actions,omitempty"`
	Operations []Operation `json:"operations,omitempty"`
	Desktop    bool        `json:"desktop,omitempty"`
}

type Connection struct {
	Info       DeviceInfo
	ReaderID   string
	Attachment any // protocol-specific receipt, e.g. an Evidence lease
	Frames     evidencereader.FrameStream
	Input      Input
}

// A default desktop grant exposes the actual device capabilities. An
// explicit scope must be supported in its entirety and never gains rights.
func (c *Connection) bind(cfg *Config) error {
	if c.Frames == nil || c.ReaderID == "" || c.Info.Name == "" || c.Info.Frames == "" {
		return ErrBinding
	}
	if cfg.Limits.Actions == 0 {
		if c.Input != nil || c.Info.Actions != "" || len(c.Info.Operations) > 0 || c.Info.Desktop {
			return ErrScope
		}
		return nil
	}
	if c.Input == nil || c.Info.Actions == "" {
		return ErrScope
	}
	if c.Info.Desktop {
		return nil
	}
	ops := c.Info.Operations
	if len(ops) == 0 || cfg.Scope.Keyboard != nil || len(cfg.Scope.ModifiedClicks) > 0 {
		return ErrScope
	}
	for i, op := range ops {
		if !op.Pointer() || slices.Contains(ops[:i], op) {
			return ErrScope
		}
	}
	if cfg.Scope.Desktop {
		cfg.Scope = Scope{Operations: slices.Clone(ops), FullScreen: true}
	}
	for _, op := range cfg.Scope.Operations {
		if !slices.Contains(ops, op) {
			return ErrScope
		}
	}
	return cfg.Validate()
}

func (c *Connection) Close(ctx context.Context) error {
	if c.Input != nil {
		c.Input.Close()
	}
	if c.Frames == nil {
		return ErrBinding
	}
	return c.Frames.Close(ctx)
}
