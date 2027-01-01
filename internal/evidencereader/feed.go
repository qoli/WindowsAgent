package evidencereader

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
)

// A Feed has one pull owner. It publishes immutable, verified samples in a
// replaceable slot. The consumer decides when a new publication
// supersedes an active inference.
type Feed struct {
	mu         sync.Mutex
	stopping   bool
	done       chan struct{}
	update     chan struct{}
	binding    chan struct{}
	current    *Sample
	err        error
	generation uint64
	stats      FeedStats
}

var ErrStopped = errors.New("EVIDENCE_FEED_STOPPED")

// The Header and its pixels are immutable. Invalid closes on a change of
// binding, a freshness barrier, a terminal error or shutdown. It does not
// by itself prove a candidate is still safe to use.
type Sample struct {
	evidencepull.Header
	Invalid  <-chan struct{}
	PulledAt time.Time `json:"-"`
	received time.Time
}

// Age is a conservative upper bound. Windows durations are differences
// between QPC samples. Include the full local pull, even if it waited for
// capture. Never subtract a Windows timestamp from a Mac timestamp.
func (s *Sample) Age() time.Duration {
	return time.Duration(s.Selected-s.Source.SystemRelativeTime)*100*time.Nanosecond + time.Since(s.PulledAt)
}

func (s *Sample) Transit() time.Duration { return s.received.Sub(s.PulledAt) }

type FeedStats struct {
	DiagnosticID                                                  string `json:"diagnosticId,omitempty"`
	Frames, Empty, Gaps, Discarded, Replaced, Barriers, Refreshes uint64
	LastGapStage                                                  string
}

// ValidateBinding is called before publishing each new binding. Even an
// intermediate foreground that never reaches inference must be checked.
type ValidateBinding func(context.Context, evidencepull.Header) error

type puller interface {
	Next(context.Context, Options) (evidencepull.Header, error)
}

// FrameStream supplies serial, verified native frames. Fresh requests must
// exclude any capture already in progress. Close releases the connection.
type FrameStream interface {
	puller
	Close(context.Context) error
}

// StartFeed borrows a lease until Stop returns. Do not call Next or Close
// directly while the feed owns the reader. Use a positive long poll.
func (r *Reader) StartFeed(ctx context.Context, opt Options, validate ValidateBinding) (*Feed, error) {
	if r == nil || r.transport == nil {
		return nil, ErrRequest
	}
	return StartFeed(ctx, r, opt, validate)
}

// StartFeed uses the same publication, revocation and barrier rules for all devices.
func StartFeed(ctx context.Context, r FrameStream, opt Options, validate ValidateBinding) (*Feed, error) {
	if r == nil || !opt.Valid() || opt.WaitMS == 0 || validate == nil {
		return nil, ErrRequest
	}
	return startFeed(ctx, r, opt, validate), nil
}

func startFeed(ctx context.Context, r puller, opt Options, validate ValidateBinding) *Feed {
	f := &Feed{done: make(chan struct{}), binding: make(chan struct{}), update: make(chan struct{})}
	go func() {
		defer close(f.done)
		err := f.pump(ctx, r, opt, validate)
		f.mu.Lock()
		defer f.mu.Unlock()
		var failure *ServerError
		if errors.As(err, &failure) {
			f.stats.DiagnosticID = failure.DiagnosticID
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if err == nil {
			err = ErrStopped
		}
		f.err = err
		f.current = nil
		close(f.binding)
		close(f.update)
	}()
	return f
}

func (f *Feed) signal() {
	close(f.update)
	f.update = make(chan struct{})
}

func (f *Feed) invalidate() {
	close(f.binding)
	f.binding = make(chan struct{})
	f.current = nil
}

func (f *Feed) pump(ctx context.Context, r puller, opt Options, validate ValidateBinding) error {
	var gen uint64
	var last evidencepull.Header
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		f.mu.Lock()
		if f.stopping {
			f.mu.Unlock()
			return nil
		}
		if f.generation != gen {
			gen = f.generation
			opt.Fresh = true
		}
		f.mu.Unlock()
		start := time.Now()
		life, cancel := context.WithTimeout(ctx, time.Duration(opt.WaitMS)*time.Millisecond+6*time.Second)
		h, err := r.Next(life, opt)
		end := time.Now()
		cancel()
		if err != nil {
			return err
		}
		// Reader.Next carries an applied threshold across empty pulls and gaps.
		opt.Fresh = false
		if h.Kind == "frame" {
			changed := last.Source == nil || last.Source.Epoch != h.Source.Epoch ||
				last.Source.Monitor != h.Source.Monitor || last.Width != h.Width || last.Height != h.Height || last.Source.HDR != h.Source.HDR
			if changed {
				f.mu.Lock()
				f.invalidate()
				f.signal()
				f.mu.Unlock()
				last = h
				last.Pixels = nil
				if err := validate(ctx, last); err != nil {
					return err
				}
			}
		}
		f.mu.Lock()
		f.stats.Replaced += h.Replaced
		f.stats.Discarded += h.Discarded
		switch h.Kind {
		case "gap":
			f.stats.Gaps++
			f.stats.LastGapStage = h.Stage
			f.current = nil
			f.signal()
		case "empty":
			f.stats.Empty++
		case "frame":
			if gen != f.generation {
				f.stats.Discarded++
			} else {
				f.stats.Frames++
				f.current = &Sample{Header: h, Invalid: f.binding, PulledAt: start, received: end}
				f.signal()
			}
		default:
			f.mu.Unlock()
			return ErrProtocol
		}
		f.mu.Unlock()
	}
}

// Barrier revokes every outstanding sample synchronously. Even an old pull
// already on the wire must finish before the next fresh request begins.
func (f *Feed) Barrier() error { return f.advance(true) }

// Refresh requests an independently timed preflight frame. Preserve the
// active pin so the owner can compare the guard against the exact proposal.
// This does not replace a post-receipt barrier.
func (f *Feed) Refresh(ctx context.Context, after uint64) (*Sample, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err := f.advance(false); err != nil {
		return nil, err
	}
	return f.Latest(ctx, after)
}

func (f *Feed) advance(revoke bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	if f.stopping {
		return ErrStopped
	}
	f.generation++
	if revoke {
		f.stats.Barriers++
		f.invalidate()
	} else {
		f.stats.Refreshes++
		f.current = nil
	}
	f.signal()
	return nil
}

func (f *Feed) Stats() FeedStats {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stats
}

// Err returns the terminal cause. A revoked sample on a healthy feed
// means the caller must rebind.
func (f *Feed) Err() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}

// Latest waits for a verified newer sample. The caller can pass the same
// cursor again to check a proposal against the most recent publication.
func (f *Feed) Latest(ctx context.Context, after uint64) (*Sample, error) {
	for {
		f.mu.Lock()
		s, err, update := f.current, f.err, f.update
		f.mu.Unlock()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, err
		}
		if s != nil && s.Sequence > after {
			return s, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-update:
		}
	}
}

// Stop waits for the current bounded pull. This leaves the lease usable for
// an independent proof, without racing a previous request at the server.
// Cancelling the feed's parent context interrupts a hung pull immediately.
func (f *Feed) Stop() error {
	f.mu.Lock()
	f.stopping = true
	f.mu.Unlock()
	<-f.done
	if errors.Is(f.err, ErrStopped) {
		return nil
	}
	return f.err
}

// Snapshot observes the slot and its change notification atomically.
// The consumer must sample again after notification. A gap has no image.
func (f *Feed) Snapshot() (*Sample, <-chan struct{}, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.current, f.update, f.err
}
