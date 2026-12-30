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
	session *session
	feed    sampleFeed
	active  *evidencereader.Sample
	cursor  uint64
	stopped bool
}

type sampleFeed interface {
	Latest(context.Context, uint64) (*evidencereader.Sample, error)
	Refresh(context.Context, uint64) (*evidencereader.Sample, error)
	Err() error
	Stats() evidencereader.FeedStats
	Barrier() error
	Stop() error
}

// OpenStream reserves one native worker pair for this session and borrows
// an attached reader. Close the stream before closing the reader and Native.
// As with Serve, a new session needs a new language process.
func (n *Native) OpenStream(ctx context.Context, r *evidencereader.Reader, opt evidencereader.Options, validate evidencereader.ValidateBinding) (*Stream, error) {
	if n == nil || !n.claimed.CompareAndSwap(false, true) || n.plan == nil || n.vision == nil || n.language == nil {
		return nil, ErrBusy
	}
	s, err := newSession(&Source{reader: r}, n)
	if err != nil {
		n.claimed.Store(false)
		return nil, err
	}
	f, err := r.StartFeed(ctx, opt, validate)
	if err != nil {
		n.claimed.Store(false)
		return nil, err
	}
	return &Stream{session: s, feed: f}, nil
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

func (s *Stream) Begin(ctx context.Context, after uint64) (*evidencereader.Sample, error) {
	s.drop()
	p, err := s.Latest(ctx, max(after, s.cursor))
	if err != nil {
		return nil, err
	}
	o := evidenceObservation(p.Header)
	s.session.identify(o)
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

// Ask cancels native work on revocation. Even if a worker races cancellation
// and returns success, that answer and its image handle cannot escape.
func (s *Stream) Ask(ctx context.Context, prompt string, limit int) (Result, error) {
	if err := s.check(); err != nil {
		return Result{}, err
	}
	if limit < 1 || limit > maxOutputTokens || strings.TrimSpace(prompt) == "" || len(prompt) > maxPromptBytes {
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
	res := Result{Event: "result", Frame: &o.Frame}
	err := s.session.infer(work, o, branch{prompt: prompt, limit: limit}, &res)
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
	return res, err
}

// Barrier must be called after an acknowledged input, never when it is
// merely proposed or sent. Any previously started request is ineligible.
func (s *Stream) Barrier() error {
	if s.stopped {
		return ErrInactive
	}
	s.drop()
	return s.feed.Barrier()
}

// Verify ends the decision stream. Join the single pull owner before
// issuing one new freshness barrier. Empty replies and gaps keep it armed.
func (s *Stream) Verify(ctx context.Context, condition string) (Result, error) {
	if err := s.check(); err != nil {
		return Result{}, err
	}
	if strings.TrimSpace(condition) == "" || len(condition) > maxPromptBytes-256 {
		return Result{}, ErrPrompt
	}
	begin := time.Now()
	s.stopped = true
	defer s.drop()
	if err := s.feed.Stop(); err != nil {
		return Result{}, err
	}
	req := Request{Frame: s.session.current.Handle, Condition: condition}
	var observe float64
	for {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		res := Result{Event: "result"}
		err := s.session.verify(ctx, req, &res)
		observe += res.ObserveMS
		if errors.Is(err, ErrGap) || errors.Is(err, ErrNoFrame) {
			continue
		}
		if err == nil && ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		res.ObserveMS = observe
		res.ElapsedMS = elapsed(begin)
		return res, err
	}
}

func (s *Stream) Close() error {
	s.stopped = true
	s.drop()
	return s.feed.Stop()
}
