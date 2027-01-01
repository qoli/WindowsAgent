package qwen4

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
)

// Stream has a single decision owner. Only the Evidence producer runs ahead.
// Begin pins the latest input for a set of branches. Latest can inspect
// candidate guards without rebinding the language worker.
type Stream struct {
	tools          *toolGroup
	session        *session
	feed           sampleFeed
	active         *evidencereader.Sample
	cursor         uint64
	stopped        bool
	reuseIdentical bool
	previous       *observation
}

type sampleFeed interface {
	Snapshot() (*evidencereader.Sample, <-chan struct{}, error)
	Latest(context.Context, uint64) (*evidencereader.Sample, error)
	Refresh(context.Context, uint64) (*evidencereader.Sample, error)
	Err() error
	Stats() evidencereader.FeedStats
	Barrier() error
	Stop() error
}

type StreamOptions struct {
	Pull evidencereader.Options
	// ReuseIdentical permits only the last verified image in this epoch.
	// Every observation still gets a distinct handle and a new answer.
	ReuseIdentical bool
}

// OpenStream reserves one native worker pair for this session and borrows
// an attached reader. Close the stream before closing the reader and Native.
// As with Serve, a new session needs a new language process.
func (n *Native) OpenStream(ctx context.Context, r *evidencereader.Reader, opt StreamOptions, validate evidencereader.ValidateBinding) (*Stream, error) {
	if n == nil || !n.claimed.CompareAndSwap(false, true) || n.plan == nil || n.vision == nil || n.language == nil {
		return nil, ErrBusy
	}
	stream, err := openStream(ctx, r, opt, validate, n)
	if err != nil {
		n.claimed.Store(false)
	}
	return stream, err
}

func openStream(ctx context.Context, r *evidencereader.Reader, opt StreamOptions, validate evidencereader.ValidateBinding, engine backend) (*Stream, error) {
	s, err := newSession(&Source{reader: r}, engine)
	if err != nil {
		return nil, err
	}
	f, err := r.StartFeed(ctx, opt.Pull, validate)
	if err != nil {
		return nil, err
	}
	return &Stream{session: s, feed: f, reuseIdentical: opt.ReuseIdentical}, nil
}

func (s *Stream) Latest(ctx context.Context, after uint64) (*evidencereader.Sample, error) {
	if s.stopped {
		return nil, ErrInactive
	}
	return s.feed.Latest(ctx, after)
}

// Refresh is a guard read. A new binding makes the outstanding proposal
// unusable even if a previous executable immediately returns.
func (s *Stream) Refresh(ctx context.Context, after uint64) (*evidencereader.Sample, error) {
	if err := s.check(); err != nil {
		return nil, err
	}
	g, err := s.feed.Refresh(ctx, max(after, s.cursor))
	if err != nil {
		return nil, err
	}
	if err = s.check(); err != nil {
		return nil, err
	}
	return g, nil
}

func (s *Stream) Stats() evidencereader.FeedStats { return s.feed.Stats() }

func (s *Stream) drop() {
	s.active = nil
	s.session.invalidate()
}

// previous is populated only after a successful, current answer. The
// reader verified the full native digest, the binding and both capture
// clocks. Reuse is limited to the one resident SVE1 buffer and its key.
// Neither the pixels nor any response text are held here.
func sameImage(before, now *observation) bool {
	if before == nil || !before.warm || before.key == 0 || before.pixels != nil || now == nil {
		return false
	}
	a, b := before.Evidence, now.Evidence
	if a == nil || b == nil || a.Source == nil || b.Source == nil || a.Kind != "frame" || b.Kind != "frame" ||
		a.RunID == "" || a.RunID != b.RunID || a.ReaderID == "" || a.ReaderID != b.ReaderID || a.Sequence == 0 || b.Sequence <= a.Sequence {
		return false
	}
	x, y := a.Source, b.Source
	return a.SHA256 != "" && a.SHA256 == b.SHA256 && a.Width == b.Width && a.Height == b.Height && a.PixelFormat == b.PixelFormat &&
		x.Epoch != 0 && x.Epoch == y.Epoch && x.Monitor == y.Monitor && x.HDR == y.HDR && x.PID == y.PID &&
		a.ForegroundExecutable == b.ForegroundExecutable && a.ForegroundPath == b.ForegroundPath &&
		x.RuleStatus == y.RuleStatus && x.RuleID == y.RuleID && x.Generation == y.Generation
}

func (s *Stream) Begin(ctx context.Context, after uint64) (*evidencereader.Sample, error) {
	s.drop()
	p, err := s.Latest(ctx, max(after, s.cursor))
	if err != nil {
		return nil, err
	}
	o := evidenceObservation(p.Header)
	s.session.identify(o)
	if s.reuseIdentical && sameImage(s.previous, o) {
		o.pixels = nil
		o.key = s.previous.key
		o.warm = true
	} else {
		s.previous = nil
	}
	s.session.current = o
	s.session.basis = &o.Frame
	s.active = p
	s.cursor = p.Sequence
	if err = s.check(); err != nil {
		s.drop()
		return nil, err
	}
	return p, nil
}

func (s *Stream) check() error {
	if s.stopped {
		return ErrInactive
	}
	if err := s.feed.Err(); err != nil {
		return err
	}
	if s.active == nil {
		return ErrStale
	}
	select {
	case <-s.active.Invalid:
		if err := s.feed.Err(); err != nil {
			return err
		}
		return ErrChanged
	default:
		return nil
	}
}

// FitsDecision uses the exact text-first template and output reservation
// used for inference. The current image counts even on a cache hit.
func (s *Stream) FitsDecision(prompt DecisionPrompt, limit int) bool {
	var plan *Plan
	switch engine := s.session.engine.(type) {
	case *Native:
		plan = engine.plan
	case *toolSlot:
		plan, _ = engine.plan.(*Plan)
	}
	if plan == nil {
		return true
	}
	ids, _, err := plan.tokenizer.decision(prompt, limit)
	if limit == RemainingContext {
		limit = 1 // At least one output token must fit.
	}
	return err == nil && limit <= plan.identity.Context-len(ids)-contextReserve
}

// Ask cancels native work on revocation. Even if a worker races cancellation
// and returns success, that answer and its image handle cannot escape.
func (s *Stream) Ask(ctx context.Context, prompt string, limit int) (Result, error) {
	return s.ask(ctx, branch{prompt: prompt, limit: limit})
}

// AskDecision reuses the current visual features, but places the image
// after the text so a different frame can extend the same history.
func (s *Stream) AskDecision(ctx context.Context, prompt DecisionPrompt, limit int) (Result, error) {
	return s.ask(ctx, branch{decision: &prompt, limit: limit})
}

func (s *Stream) ask(ctx context.Context, b branch) (Result, error) {
	if err := s.check(); err != nil {
		return Result{}, err
	}
	if (b.limit < 1 && b.limit != RemainingContext) || (b.decision == nil && strings.TrimSpace(b.prompt) == "") {
		return Result{}, ErrPrompt
	}
	begin := time.Now()
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	go func(invalid <-chan struct{}) {
		select {
		case <-invalid:
			cancel()
		case <-work.Done():
		}
	}(s.active.Invalid)
	o := s.session.current
	if s.tools != nil {
		slot, ok := s.session.engine.(*toolSlot)
		if !ok {
			return Result{}, ErrRequest
		}
		// A warm observation belongs to one frame, but the selected worker
		// may not have encoded it yet. Always return to the native pixels.
		if o.warm && slot.worker.key != o.key {
			o.pixels = s.active.Pixels
			o.warm = false
			s.previous = nil
		}
	}
	res := Result{Event: "result", Frame: &o.Frame}
	if s.reuseIdentical && s.previous != nil && s.previous != o {
		res.ReusedImage = s.previous.Evidence.Sequence
	}
	// An interrupted encode can leave the backing buffer partially filled.
	// Never restore the entry on error, revocation, deadline or STOP.
	s.previous = nil
	err := s.session.infer(work, o, b, &res)
	res.ElapsedMS = elapsed(begin)
	switch {
	case errors.Is(err, ErrVision), errors.Is(err, ErrLanguage), errors.Is(err, ErrPrefix):
		s.drop()
		s.stopped = true
		return Result{}, err
	case ctx.Err() != nil:
		s.drop()
		return Result{}, ctx.Err()
	}
	if cause := s.check(); cause != nil {
		s.drop()
		return Result{}, cause
	}
	if err != nil && !errors.Is(err, ErrOutput) && !errors.Is(err, ErrLimit) {
		s.drop()
	}
	if err == nil && s.reuseIdentical {
		s.previous = o
	}
	return res, err
}

// Barrier is required after WAIT, a veto or an acknowledged input. An
// in-flight pull cannot satisfy it. The previous image may only be used
// again if the next eligible frame independently matches it in full.
func (s *Stream) Barrier() error {
	if s.stopped {
		return ErrInactive
	}
	s.drop()
	return s.feed.Barrier()
}

// Verify uses the existing feed's independent freshness barrier. A negative
// proof consumes its handle, but leaves the worker and reader available.
func (s *Stream) Verify(ctx context.Context, condition string, limit int) (Result, error) {
	if s.session.engine == nil {
		return Result{}, ErrRequest
	}
	condition = strings.TrimSpace(condition)
	if condition == "" || (limit < 1 && limit != RemainingContext) {
		return Result{}, ErrPrompt
	}
	begin := time.Now()
	p, err := s.Refresh(ctx, s.cursor)
	s.previous = nil
	if err != nil {
		return Result{}, err
	}
	defer s.drop()
	if !sameProofBinding(s.active, p) {
		return Result{}, ErrChanged
	}
	s.cursor = p.Sequence
	o := evidenceObservation(p.Header)
	s.session.identify(o)
	res := Result{Event: "result", Frame: &o.Frame, ObserveMS: elapsed(begin)}
	err = s.session.prove(ctx, o, condition, &res, limit)
	res.ElapsedMS = elapsed(begin)
	if err != nil {
		return res, err
	}
	if err = s.check(); err != nil {
		return Result{}, err
	}
	return res, ctx.Err()
}

func sameProofBinding(a, b *evidencereader.Sample) bool {
	return a.Invalid == b.Invalid && a.Source != nil && b.Source != nil && a.Source.Epoch == b.Source.Epoch &&
		a.Source.Monitor == b.Source.Monitor && a.Source.HDR == b.Source.HDR && a.Width == b.Width && a.Height == b.Height &&
		a.RunID == b.RunID && a.ReaderID == b.ReaderID && b.Sequence > a.Sequence && b.After > 0
}

func (s *Stream) Close() error {
	s.stopped = true
	s.previous = nil
	s.drop()
	return s.feed.Stop()
}

// Snapshot never touches worker state. A watcher may call it during Ask.
func (s *Stream) Snapshot() (*evidencereader.Sample, <-chan struct{}, error) {
	return s.feed.Snapshot()
}
