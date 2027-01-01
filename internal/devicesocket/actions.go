package devicesocket

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/realtime"
)

// Keep wire fields independent of realtime.Call. Send only a binding and
// a literal native-pixel operation.
type command struct {
	Type       string  `json:"type"`
	ID         uint64  `json:"id"`
	Epoch      uint64  `json:"epoch"`
	Sequence   uint64  `json:"sequence"`
	Op         string  `json:"op"`
	From       *[2]int `json:"from,omitempty"`
	To         *[2]int `json:"to,omitempty"`
	DurationMS uint32  `json:"durationMs,omitempty"`
	Motion     string  `json:"motion,omitempty"`
}

type reply struct {
	ID    uint64 `json:"id"`
	State string `json:"state"`
	Code  string `json:"code,omitempty"`
}

type actions struct {
	*channel
	run, reader string
	ops         []realtime.Operation
	id          uint64
}

func (a *actions) Close() { _ = a.channel.Close() }

func (a *actions) request(ctx context.Context, h evidencepull.Header, op realtime.Operation, kind string) (command, error) {
	if err := ctx.Err(); err != nil {
		return command{}, err
	}
	if h.ReaderID != a.reader || h.RunID != a.run || h.Source == nil || h.Source.Epoch == 0 || h.Sequence == 0 ||
		!op.Pointer() || !slices.Contains(a.ops, op) {
		return command{}, realtime.ErrBinding
	}
	a.id++
	return command{Type: kind, ID: a.id, Epoch: h.Source.Epoch, Sequence: h.Sequence, Op: string(op)}, nil
}

func (a *actions) expect(state string) error {
	var r reply
	if err := a.read(&r); err != nil {
		return err
	}
	if r.ID != a.id {
		return realtime.ErrReceipt
	}
	if r.State == "CANCELLED" && r.Code == "" {
		return ErrCancelled
	}
	if r.State == "FAILED" && identifier.MatchString(r.Code) {
		return fmt.Errorf("%w: %s", realtime.ErrReceipt, r.Code)
	}
	if r.State != state || r.Code != "" {
		return realtime.ErrReceipt
	}
	return nil
}

func (a *actions) Preflight(ctx context.Context, h evidencepull.Header, op realtime.Operation) error {
	req, err := a.request(ctx, h, op, "preflight")
	if err != nil {
		return err
	}
	if err = a.SetDeadline(time.Now().Add(6 * time.Second)); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, a.Close)
	defer stop()
	if err = a.send(req); err != nil {
		return err
	}
	return a.expect("READY")
}

func (a *actions) Dispatch(ctx context.Context, h evidencepull.Header, c realtime.Call, accept func(realtime.Submission) error) (realtime.Receipt, error) {
	var zero realtime.Receipt
	req, err := a.request(ctx, h, c.Op, "dispatch")
	if err != nil {
		return zero, err
	}
	if c.Protocol != realtime.ToolProtocol || c.ID == "" || c.ModifierKeys != "" || c.KeyInput != (realtime.KeyInput{}) || accept == nil ||
		c.Guard != (realtime.FrameRef{Run: h.RunID, Reader: h.ReaderID, Epoch: h.Source.Epoch, Sequence: h.Sequence, Digest: h.SHA256}) {
		return zero, realtime.ErrBinding
	}
	inside := func(p realtime.Point) bool { return p.X >= 0 && p.Y >= 0 && p.X < h.Width && p.Y < h.Height }
	if !inside(c.Point) {
		return zero, realtime.ErrVeto
	}
	req.From = &[2]int{c.Point.X, c.Point.Y}
	if c.Op == realtime.Drag {
		if !inside(c.To) || c.DurationMS < 32 || c.DurationMS > 2000 {
			return zero, realtime.ErrVeto
		}
		req.To = &[2]int{c.To.X, c.To.Y}
		req.DurationMS = c.DurationMS
		req.Motion = "linear"
		if c.SpringDrag {
			req.Motion = "spring"
		}
	} else if c.DurationMS != 0 || c.SpringDrag || c.To != (realtime.Point{}) {
		return zero, realtime.ErrReceipt
	}
	if err = a.SetDeadline(time.Now().Add(8 * time.Second)); err != nil {
		return zero, err
	}
	// EOF on the request half cancels playback. Keep reading until the
	// device releases its buttons and acknowledges, or the deadline expires.
	stop := context.AfterFunc(ctx, func() {
		if conn, ok := a.Conn.(*net.UnixConn); ok {
			_ = conn.CloseWrite()
			_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		} else {
			a.Close()
		}
	})
	defer stop()
	if err = a.send(req); err != nil {
		return zero, err
	}
	if err = a.expect("ACCEPTED"); err != nil {
		return zero, err
	}
	sub := realtime.Submission{Call: c, Invocation: fmt.Sprintf("act_device_%d", req.ID)}
	if err = accept(sub); err != nil {
		a.Close()
		return zero, err
	}
	if err = a.expect("COMPLETED"); err != nil {
		return zero, errors.Join(ctx.Err(), err)
	}
	return realtime.Receipt{Submission: sub, State: "COMPLETED"}, nil
}
