package evidencereader

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

type poll struct {
	calls     chan Options
	responses chan evidencepull.Header
}

func (p poll) Next(ctx context.Context, opt Options) (evidencepull.Header, error) {
	select {
	case p.calls <- opt:
	case <-ctx.Done():
		return evidencepull.Header{}, ctx.Err()
	}
	select {
	case h, ok := <-p.responses:
		if !ok {
			return evidencepull.Header{}, ErrTransport
		}
		return h, nil
	case <-ctx.Done():
		return evidencepull.Header{}, ctx.Err()
	}
}

func testSample(seq, epoch uint64) evidencepull.Header {
	var h evidencepull.Header
	h.Kind = "frame"
	h.Sequence = seq
	h.Width, h.Height = 1, 1
	h.Source = &videocapture.Source{Epoch: epoch, Monitor: "one", SystemRelativeTime: 10000}
	h.Selected, h.Ready = 30000, 40000
	h.Pixels = []byte{byte(seq), 0, 0, 255}
	return h
}

func feedFixture(t *testing.T, validate ValidateBinding) (context.Context, *Feed, poll) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	p := poll{make(chan Options, 1), make(chan evidencepull.Header, 1)}
	f := startFeed(ctx, p, Options{WaitMS: 200, MaxAgeMS: 500, Fresh: true}, validate)
	t.Cleanup(func() { cancel(); f.Stop() })
	return ctx, f, p
}

func (p poll) want(t *testing.T, fresh bool) {
	t.Helper()
	select {
	case o := <-p.calls:
		if o.Fresh != fresh || o.WaitMS != 200 || o.MaxAgeMS != 500 {
			t.Fatalf("bad pull: %+v", o)
		}
	case <-time.After(time.Second):
		t.Fatal("missing pull")
	}
}

func TestFeedKeepsLatestWhileDecisionPinned(t *testing.T) {
	var seen []uint64
	ctx, f, p := feedFixture(t, func(_ context.Context, h evidencepull.Header) error {
		if h.Pixels != nil {
			return ErrProtocol
		}
		seen = append(seen, h.Source.Epoch)
		return nil
	})
	p.want(t, true)
	p.responses <- testSample(1, 1)
	first, err := f.Latest(ctx, 0)
	if err != nil || first.Age() < 2*time.Millisecond || first.Transit() < 0 {
		t.Fatalf("first: %v", err)
	}
	for i := uint64(2); i <= 30; i++ {
		p.want(t, false)
		p.responses <- testSample(i, 1)
	}
	last, err := f.Latest(ctx, 29)
	if err != nil || last.Sequence != 30 || first.Pixels[0] != 1 || last.Invalid != first.Invalid {
		t.Fatalf("wrong slot: %v", err)
	}
	select {
	case <-first.Invalid:
		t.Fatal("ordinary motion cancelled the decision")
	default:
	}
	p.want(t, false)
	p.responses <- testSample(31, 2)
	p.want(t, false)
	p.responses <- testSample(32, 3)
	now, err := f.Latest(ctx, 31)
	if err != nil || now.Invalid == first.Invalid || !reflect.DeepEqual(seen, []uint64{1, 2, 3}) {
		t.Fatalf("lost transition: %v, %v", err, seen)
	}
	select {
	case <-first.Invalid:
	default:
		t.Fatal("return to same screen resurrected old decision")
	}
	p.want(t, false)
	resized := testSample(33, 3)
	resized.Source.Monitor = "two"
	p.responses <- resized
	if _, err := f.Latest(ctx, 32); err != nil {
		t.Fatal(err)
	}
	select {
	case <-now.Invalid:
	default:
		t.Fatal("monitor switch did not revoke guard")
	}
}

func TestFeedReceiptDuringPull(t *testing.T) {
	ctx, f, p := feedFixture(t, func(context.Context, evidencepull.Header) error { return nil })
	p.want(t, true)
	p.responses <- testSample(1, 1)
	old, err := f.Latest(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	p.want(t, false)
	if err := f.Barrier(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-old.Invalid:
	default:
		t.Fatal("revocation not synchronous")
	}
	p.responses <- testSample(2, 1)
	p.want(t, true)
	var h evidencepull.Header
	h.Kind = "empty"
	p.responses <- h
	p.want(t, false)
	h.Kind, h.Stage = "gap", "capture"
	p.responses <- h
	p.want(t, false)
	f.mu.Lock()
	if f.current != nil {
		t.Error("barrier admitted stale observation")
	}
	f.mu.Unlock()
	p.responses <- testSample(3, 1)
	next, err := f.Latest(ctx, 0)
	if err != nil || next.Sequence != 3 || next.Invalid == old.Invalid {
		t.Fatalf("old response admitted: %v", err)
	}
	if got := f.Stats(); got != (FeedStats{Frames: 2, Barriers: 1, Discarded: 1, Empty: 1, Gaps: 1, LastGapStage: "capture"}) {
		t.Fatalf("stats: %+v", got)
	}
}

func TestFeedTerminalFailureRevokesOutstandingDecision(t *testing.T) {
	for _, want := range []error{ErrTransport, ErrBinding, ErrProtocol} {
		t.Run(want.Error(), func(t *testing.T) {
			ctx, f, p := feedFixture(t, func(_ context.Context, h evidencepull.Header) error {
				if h.Source.Epoch > 1 {
					return ErrBinding
				}
				return nil
			})
			p.want(t, true)
			p.responses <- testSample(1, 1)
			first, err := f.Latest(ctx, 0)
			if err != nil {
				t.Fatal(err)
			}
			p.want(t, false)
			switch want {
			case ErrTransport:
				close(p.responses)
			case ErrProtocol:
				p.responses <- evidencepull.Header{}
			case ErrBinding:
				// Even an in-flight pre-barrier binding must be authorized.
				if err := f.Barrier(); err != nil {
					t.Fatal(err)
				}
				p.responses <- testSample(2, 2)
			}
			if _, err = f.Latest(ctx, 1); !errors.Is(err, want) || !errors.Is(f.Barrier(), want) || !errors.Is(f.Stop(), want) {
				t.Fatalf("lost terminal cause: %v", err)
			}
			select {
			case <-first.Invalid:
			default:
				t.Fatal("unrevoked observation")
			}
		})
	}
}

func TestFeedCancelledPullAndInvalidOptions(t *testing.T) {
	var r Reader
	if _, err := r.StartFeed(context.Background(), Options{}, nil); err != ErrRequest {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := poll{make(chan Options, 1), nil}
	f := startFeed(ctx, p, Options{Fresh: true, WaitMS: 200, MaxAgeMS: 500}, nil)
	p.want(t, true)
	cancel()
	if !errors.Is(f.Stop(), context.Canceled) {
		t.Fatal("lost cancellation")
	}
	if _, err := f.Latest(context.Background(), 0); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestPreflightRefreshRetainsPinButSkipsOutstandingPull(t *testing.T) {
	ctx, f, p := feedFixture(t, func(context.Context, evidencepull.Header) error { return nil })
	p.want(t, true)
	p.responses <- testSample(1, 1)
	pin, err := f.Latest(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	p.want(t, false)
	f.mu.Lock()
	changed := f.update
	f.mu.Unlock()
	go func() {
		select {
		case <-changed:
			p.responses <- testSample(2, 1)
		case <-ctx.Done():
			return
		}
		select {
		case opt := <-p.calls:
			if !opt.Fresh {
				t.Error("missing fresh preflight")
			}
			p.responses <- testSample(3, 1)
		case <-ctx.Done():
		}
	}()
	guard, err := f.Refresh(ctx, 1)
	if err != nil || guard.Sequence != 3 || guard.Invalid != pin.Invalid || f.Stats().Refreshes != 1 {
		t.Fatal("stale guard", err)
	}
	select {
	case <-pin.Invalid:
		t.Fatal("preflight revoked its own proposal")
	default:
	}
}

func TestPublishIntermediateForegroundAndRevokeOldFrames(t *testing.T) {
	ctx, f, p := feedFixture(t, func(context.Context, evidencepull.Header) error { return nil })
	p.want(t, true)
	p.responses <- testSample(1, 1)
	a, err := f.Latest(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := uint64(2); i <= 4; i++ {
		p.want(t, false)
		p.responses <- testSample(i, 2)
	}
	p.want(t, false)
	select {
	case <-a.Invalid:
	default:
		t.Fatal("old frame survived")
	}
	mid, err := f.Latest(ctx, 1)
	if err != nil || mid.Sequence != 4 {
		t.Fatal(err, mid)
	}
	p.responses <- testSample(5, 3)
	z, err := f.Latest(ctx, 4)
	if err != nil || z.Sequence != 5 || f.Stats().Discarded != 0 {
		t.Fatal(err, z, f.Stats())
	}
	select {
	case <-mid.Invalid:
	default:
		t.Fatal("intermediate frame survived")
	}
}
