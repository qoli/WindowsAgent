package realtime

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSingleFlightWhileEvidenceAdvances(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s, m := fixtureSession(t, "ready", "RIGHT blue panel", "100,20", "changed", "DONE")
	turn, err := s.Next(ctx, allowBoundary)
	if err != nil {
		t.Fatal(err)
	}
	ack := make(chan Submission, 1)
	release := make(chan struct{})
	invoke := func(ctx context.Context, c Call, accepted func(Submission) error) (Receipt, error) {
		a := Submission{c, "act_fixture"}
		if err := accepted(a); err != nil {
			return Receipt{}, err
		}
		select {
		case <-ctx.Done():
			return Receipt{}, ctx.Err()
		case <-release:
		}
		return Receipt{a, "COMPLETED"}, nil
	}
	guard := m.sample(1)
	if _, err := s.Send(ctx, turn.ID, turn.Sample, invoke, recorded); err != ErrFrame {
		t.Fatal("guard not newer")
	}
	// Discard edits made by the caller after the model's decision.
	initial := turn.Point
	turn.Point = Point{9, 9}
	turn.Op = Click
	call, err := s.Send(ctx, turn.ID, guard, invoke, func(a Submission) error { ack <- a; return nil })
	if err != nil || call.Op != Right || call.Point != initial {
		t.Fatalf("mutated call %+v %v", call, err)
	}
	select {
	case a := <-ack:
		if a.Call != call {
			t.Fatal("wrong ack")
		}
	case <-ctx.Done():
		t.Fatal("Send did not return independently")
	}
	for range 12 {
		m.sample(guard.Sequence)
	}
	if _, err = s.Send(ctx, turn.ID, guard, invoke, recorded); err != ErrPending {
		t.Fatal("sent twice")
	}
	if err = s.Discard(turn.ID); err != ErrPending {
		t.Fatal("dropped in-flight call")
	}
	if _, err = s.Next(ctx, allowBoundary); err != ErrPending || m.barriers != 0 || len(s.history) != 0 {
		t.Fatal("acted on an acceptance")
	}
	close(release)
	r, err := s.Receive()
	if err != nil || r.Invocation != "act_fixture" || m.barriers != 1 {
		t.Fatal("receipt", r, err)
	}
	if _, err = s.Receive(); err != ErrPending {
		t.Fatal("receipt consumed twice")
	}
	next, err := s.Next(ctx, allowBoundary)
	if err != nil || next.Frame.Sequence <= guard.Sequence+12 || next.Frame.Digest != turn.Frame.Digest {
		t.Fatal("expected newer observation with identical pixels")
	}
}

func TestNoReplayAfterUncertainDispatch(t *testing.T) {
	for _, mode := range []string{"missing", "duplicate", "bad-id", "bad-call", "dropped", "unknown", "mixed", "late-unsent", "failed", "altered", "log-failure", "early-error", "reused-id"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s, m := fixtureSession(t, "a", "CLICK target", "0,0")
			turn, err := s.Next(ctx, allowBoundary)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "reused-id" {
				s.invocations["act_one"] = true
			}
			count := 0
			invoke := func(_ context.Context, c Call, accepted func(Submission) error) (Receipt, error) {
				count++
				a := Submission{c, "act_one"}
				if mode == "bad-id" {
					a.Invocation = "../act_x"
				}
				if mode == "bad-call" {
					a.Call.Guard.Sequence++
				}
				if mode == "early-error" {
					return Receipt{}, context.Canceled
				}
				if mode != "missing" {
					_ = accepted(a)
				}
				if mode == "duplicate" {
					_ = accepted(a)
				}
				r := Receipt{a, "COMPLETED"}
				switch mode {
				case "dropped":
					return Receipt{}, nil
				case "unknown":
					return Receipt{}, context.DeadlineExceeded
				case "mixed":
					r.Invocation = "act_two"
				case "late-unsent":
					return Receipt{}, ErrSuperseded
				case "failed":
					r.State = "FAILED"
				case "altered":
					r.Call.Point.X++
				}
				return r, nil
			}
			log := func(Submission) error {
				if mode == "log-failure" {
					return errors.New("disk full")
				}
				return nil
			}
			if _, err = s.Send(ctx, turn.ID, m.sample(1), invoke, log); err != nil {
				t.Fatal(err)
			}
			if _, err = s.Receive(); !errors.Is(err, ErrUncertain) {
				t.Fatalf("unexpected outcome: %v", err)
			}
			if _, err = s.Next(ctx, allowBoundary); err != ErrClosed || count != 1 || m.barriers != 0 || len(s.history) != 0 {
				t.Fatal("allowed uncertain replay")
			}
		})
	}
}

func TestDefinitePreflightSupersessionHasNoReceipt(t *testing.T) {
	s, m := fixtureSession(t, "ready", "CLICK target", "20,40", "new", "HANDOFF")
	ctx := context.Background()
	turn, err := s.Next(ctx, allowBoundary)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Send(ctx, turn.ID, m.sample(1), func(context.Context, Call, func(Submission) error) (Receipt, error) {
		return Receipt{}, ErrSuperseded
	}, recorded); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Receive(); err != ErrSuperseded || len(s.history) != 0 {
		t.Fatal(err)
	}
	if turn, err = s.Next(ctx, allowBoundary); err != nil || turn.Op != Handoff {
		t.Fatal(err)
	}
}

func TestCancelledToolMustJoin(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, m := fixtureSession(t, "a", "CLICK target", "1,2")
	turn, err := s.Next(ctx, allowBoundary)
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan struct{})
	joined := make(chan struct{})
	_, err = s.Send(ctx, turn.ID, m.sample(1), func(ctx context.Context, c Call, a func(Submission) error) (Receipt, error) {
		defer close(joined)
		if err := a(Submission{c, "act_test"}); err != nil {
			return Receipt{}, err
		}
		close(accepted)
		<-ctx.Done()
		return Receipt{}, ctx.Err()
	}, recorded)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-accepted:
	case <-time.After(time.Second):
		t.Fatal("missing acceptance")
	}
	cancel()
	if _, err = s.Receive(); !errors.Is(err, ErrUncertain) || !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case <-joined:
	default:
		t.Fatal("unjoined worker")
	}
}

func TestPrewriteFailureDoesNotImplyUncertainInput(t *testing.T) {
	s, m := fixtureSession(t, "ready", "CLICK panel", "512,512")
	ctx := context.Background()
	turn, err := s.Next(ctx, allowBoundary)
	if err != nil {
		t.Fatal(err)
	}
	entered := false
	guard := m.sample(turn.Frame.Sequence)
	_, err = s.send(ctx, turn.ID, guard, func(Call) error { return ErrJournal }, func(context.Context, Call, func(Submission) error) (Receipt, error) {
		entered = true
		return Receipt{}, ErrUncertain
	}, recorded)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Receive(); err != ErrJournal || entered || !s.terminal || m.barriers != 0 {
		t.Fatalf("pre-write failure: %v", err)
	}
}
