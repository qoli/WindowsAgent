package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/pointermotion"
)

// PointerHoldMS is the button-down interval for a realtime click on any device.
const PointerHoldMS = tapMS

const ToolProtocol = "windowsagent-realtime-tool-v1"

var (
	ErrReceipt   = errors.New("REALTIME_INVALID_RECEIPT")
	ErrUncertain = errors.New("REALTIME_UNCERTAIN_INPUT")
	invocationID = regexp.MustCompile(`^act_[A-Za-z0-9_-]{1,128}$`)
)

// This is a local, typed protocol with one trusted host. It is not a
// network endpoint. The host receives a literal operation, never a plan.
type Call struct {
	SpringDrag bool      `json:"springDrag,omitempty"`
	Protocol   string    `json:"protocol"`
	ID         string    `json:"callId"`
	Frame      FrameRef  `json:"frame"`
	Guard      FrameRef  `json:"guard"`
	Op         Operation `json:"op"`
	Point      Point     `json:"point"`
	To         Point     `json:"to"`
	DurationMS uint32    `json:"durationMs,omitempty"`
	ModifiedInput
	KeyInput
}

func (c Call) MarshalJSON() ([]byte, error) {
	type plain Call
	return json.Marshal(struct {
		plain
		Point *Point `json:"point,omitempty"`
		To    *Point `json:"to,omitempty"`
	}{plain(c), c.Op.point(c.Point), c.Op.destination(c.To)})
}

type Submission struct {
	Call       Call   `json:"call"`
	Invocation string `json:"invocationId"`
}

type Receipt struct {
	Submission
	State string `json:"state"`
}

// The adapter reports acceptance synchronously exactly once, then validates
// terminal status against the actual dispatched input. It must honor
// cancellation, drain any outstanding invocation and never retry a write.
type Invoke func(context.Context, Call, func(Submission) error) (Receipt, error)

type outcome struct {
	receipt Receipt
	err     error
}

type flight struct {
	done chan outcome
}

func (s *Session) call(id string, g *evidencereader.Sample) (Call, error) {
	if err := s.expect(id); err != nil {
		return Call{}, err
	}
	t := s.pending
	if !t.Op.input() {
		return Call{}, ErrPending
	}
	if t.Op.Keyboard() && !s.scope.permitKeyboard(t.Decision) {
		return Call{}, ErrVeto
	}
	p := t.Sample
	if (t.ModifierKeys != "" || t.Op == Drag || t.Op == Move || s.scope.limitsButton(t.Op)) && !s.scope.permitProposal(t.Proposal, p.Width, p.Height) {
		return Call{}, ErrVeto
	}
	if g == nil || g.Kind != "frame" || g.Source == nil || g.Sequence <= p.Sequence || g.SHA256 == "" || g.RunID != p.RunID || g.ReaderID != p.ReaderID ||
		g.Invalid != p.Invalid || g.Source.Epoch != p.Source.Epoch || g.Width != p.Width || g.Height != p.Height {
		return Call{}, ErrFrame
	}
	select {
	case <-p.Invalid:
		return Call{}, ErrSuperseded
	default:
	}
	c := Call{Protocol: ToolProtocol, ID: t.ID, Frame: t.Frame, Guard: reference(g.Header), Op: t.Op, Point: t.Point, To: t.To, ModifiedInput: t.ModifiedInput, KeyInput: t.KeyInput}
	if t.Op == Drag {
		c.DurationMS = s.dragDurationMS
		if c.DurationMS == 0 {
			c.SpringDrag = true
			c.DurationMS = pointermotion.SpringDragMS(c.To.X-c.Point.X, c.To.Y-c.Point.Y, p.Width, p.Height)
		}
	}
	return c, nil
}

// Send schedules one already guarded operation. The caller supplies only
// the proposal ID and fresh guard. No input arguments can be replaced.
// The host persists the call metadata before the first write.
func (s *Session) Send(ctx context.Context, id string, guard *evidencereader.Sample, invoke Invoke, accepted func(Submission) error) (Call, error) {
	return s.send(ctx, id, guard, nil, invoke, accepted)
}

// Before is a read-only check on the tool worker. A local error here
// cannot imply an uncertain Windows input. Only invoke may write.
func (s *Session) send(ctx context.Context, id string, guard *evidencereader.Sample, before func(Call) error, invoke Invoke, accepted func(Submission) error) (Call, error) {
	if invoke == nil || accepted == nil {
		return Call{}, ErrTask
	}
	call, err := s.call(id, guard)
	if err != nil {
		return Call{}, err
	}
	if err = ctx.Err(); err != nil {
		return Call{}, err
	}
	f := &flight{done: make(chan outcome, 1)}
	s.flight = f
	go func() {
		select {
		case <-guard.Invalid:
			f.done <- outcome{err: ErrSuperseded}
			return
		case <-ctx.Done():
			f.done <- outcome{err: ctx.Err()}
			return
		default:
		}
		if before != nil {
			if err := before(call); err != nil {
				f.done <- outcome{err: err}
				return
			}
		}
		var submission Submission
		var protocolErr error
		received := false
		receipt, err := invoke(ctx, call, func(a Submission) error {
			if received || protocolErr != nil || a.Call != call || !invocationID.MatchString(a.Invocation) || s.invocations[a.Invocation] {
				protocolErr = ErrReceipt
				return protocolErr
			}
			received = true
			submission = a
			protocolErr = accepted(a)
			return protocolErr
		})
		if protocolErr == nil && err == nil && (!received || receipt.Submission != submission || receipt.State != "COMPLETED") {
			protocolErr = ErrReceipt
		}
		if err != nil || protocolErr != nil {
			// Once the adapter has been entered only a definite pre-write
			// supersession may allow replanning. A post-accept failure cannot.
			if !received && protocolErr == nil && err == ErrSuperseded {
				f.done <- outcome{err: ErrSuperseded}
				return
			}
			f.done <- outcome{err: errors.Join(ErrUncertain, protocolErr, err)}
			return
		}
		f.done <- outcome{receipt: receipt}
	}()
	return call, nil
}

// Receive consumes the flight once. It waits even on cancellation so a
// provider cannot outlive the trace or be mistaken for the next operation.
// The Evidence producer remains active until explicitly stopped.
func (s *Session) Receive() (Receipt, error) {
	if s.flight == nil {
		return Receipt{}, ErrPending
	}
	out := <-s.flight.done
	s.flight = nil
	if out.err != nil {
		s.pending = nil
		s.terminal = out.err != ErrSuperseded
		return Receipt{}, out.err
	}
	s.invocations[out.receipt.Invocation] = true
	s.previous = out.receipt.Call.Guard
	return out.receipt, s.remember(acknowledged)
}
