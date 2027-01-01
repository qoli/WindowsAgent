package realtime

import (
	"context"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
)

// WindowsDevice preserves the installed Agent's Evidence lease, binding
// checks, input receipts and independent recording ownership.
type WindowsDevice struct {
	Peer   *evidencereader.Peer
	Origin string
}

func (d WindowsDevice) Attach(ctx context.Context, req DeviceRequest) (*Connection, error) {
	if d.Peer == nil {
		return nil, ErrTask
	}
	c := &Connection{Info: DeviceInfo{Name: "windowsagent"}}
	if req.Input {
		w, err := NewWindows(d.Origin, req.Record)
		if err != nil {
			return nil, err
		}
		c.Input = w
		c.Info.Actions = ToolProtocol
		c.Info.Desktop = true
		c.Info.Operations = DesktopScope().Operations
	}
	r, err := d.Peer.Attach(ctx, req.RunID, req.FPS, req.Listening)
	if err != nil {
		if c.Input != nil {
			c.Input.Close()
		}
		return nil, err
	}
	lease := r.Lease()
	c.Info.Frames = lease.Protocol
	c.ReaderID, c.Attachment, c.Frames = lease.ReaderID, lease, r
	return c, nil
}
