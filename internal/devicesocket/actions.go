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
	Type           string   `json:"type"`
	ID             uint64   `json:"id"`
	Epoch          uint64   `json:"epoch"`
	Sequence       uint64   `json:"sequence"`
	Op             string   `json:"op"`
	From           *[2]int  `json:"from,omitempty"`
	To             *[2]int  `json:"to,omitempty"`
	Approach       []sample `json:"approach,omitempty"`
	PressDelayMS   int      `json:"pressDelayMs,omitempty"`
	Drag           []sample `json:"drag,omitempty"`
	ReleaseDelayMS int      `json:"releaseDelayMs,omitempty"`
}

type reply struct {
	ID           uint64 `json:"id"`
	State        string `json:"state"`
	Code         string `json:"code,omitempty"`
	Cursor       []*int `json:"cursor,omitempty"`
	CursorSource string `json:"cursorSource,omitempty"`
}

type preflight struct {
	frame         realtime.FrameRef
	op            realtime.Operation
	width, height int
	cursor        [2]int
}

type actions struct {
	*channel
	run, reader string
	ops         []realtime.Operation
	id          uint64
	pending     *preflight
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

func (a *actions) expect(state string, r *reply) error {
	if err := a.read(r); err != nil {
		return err
	}
	if r.ID != a.id || (r.State != "READY" && (r.Cursor != nil || r.CursorSource != "")) {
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
	a.pending = nil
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
	var r reply
	if err = a.expect("READY", &r); err != nil {
		return err
	}
	if len(r.Cursor) != 2 || r.Cursor[0] == nil || r.Cursor[1] == nil || (r.CursorSource != "native" && r.CursorSource != "virtual") {
		return ErrProtocol
	}
	x, y := *r.Cursor[0], *r.Cursor[1]
	if x < 0 || y < 0 || x >= h.Width || y >= h.Height {
		return ErrProtocol
	}
	a.pending = &preflight{
		frame: realtime.FrameRef{Run: h.RunID, Reader: h.ReaderID, Epoch: h.Source.Epoch, Sequence: h.Sequence, Digest: h.SHA256},
		op:    op, width: h.Width, height: h.Height, cursor: [2]int{x, y},
	}
	return nil
}

func (a *actions) Dispatch(ctx context.Context, h evidencepull.Header, c realtime.Call, accept func(realtime.Submission) error) (realtime.Receipt, error) {
	var zero realtime.Receipt
	prev := a.pending
	a.pending = nil
	req, err := a.request(ctx, h, c.Op, "dispatch")
	if err != nil {
		return zero, err
	}
	if prev == nil || prev.frame != c.Frame || prev.op != c.Op || prev.frame.Epoch != h.Source.Epoch || prev.frame.Sequence >= h.Sequence ||
		prev.width != h.Width || prev.height != h.Height ||
		c.Protocol != realtime.ToolProtocol || c.ID == "" || c.ModifierKeys != "" || c.KeyInput != (realtime.KeyInput{}) || accept == nil ||
		c.Guard != (realtime.FrameRef{Run: h.RunID, Reader: h.ReaderID, Epoch: h.Source.Epoch, Sequence: h.Sequence, Digest: h.SHA256}) {
		return zero, realtime.ErrBinding
	}
	if err = req.plan(c, prev); err != nil {
		return zero, err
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
	if err = a.expect("ACCEPTED", &reply{}); err != nil {
		return zero, err
	}
	sub := realtime.Submission{Call: c, Invocation: fmt.Sprintf("act_device_%d", req.ID)}
	if err = accept(sub); err != nil {
		a.Close()
		return zero, err
	}
	if err = a.expect("COMPLETED", &reply{}); err != nil {
		return zero, errors.Join(ctx.Err(), err)
	}
	return realtime.Receipt{Submission: sub, State: "COMPLETED"}, nil
}
