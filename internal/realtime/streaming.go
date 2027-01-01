package realtime

import (
	"context"
	"image"
	"sync/atomic"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/qwen4"
)

// Input permissions and diagnostic regions never select inference evidence.
type visualBasis struct {
	source *evidencereader.Sample
	areas  []image.Rectangle
}

func (s *Session) basis(t *Turn, region *image.Rectangle) visualBasis {
	b := visualBasis{source: t.Sample}
	// Compare with the original evidence too, so a sequence of small
	// changes cannot silently move an address over a long series of calls.
	if t.origin != nil {
		b.source = t.origin
	}
	for _, branch := range t.Branches {
		if (branch.Stage == Zoom || branch.Stage == Inspect || branch.Stage == Baseline) && branch.Region != nil && (t.Grid == nil || !branch.Region.In(t.Grid.Region)) {
			b.areas = append(b.areas, *branch.Region)
		}
	}
	if region != nil {
		b.areas = append(b.areas, *region)
	}
	if t.Grid != nil {
		b.areas = append(b.areas, t.Grid.Region)
	}
	return b
}

func (b visualBasis) check(next *evidencereader.Sample) error {
	p := b.source
	if next == nil || next.Sequence <= p.Sequence {
		return nil
	}
	if err := compareBinding(p, next); err != nil {
		return err
	}
	if p.SHA256 == next.SHA256 {
		return nil
	}
	if len(b.areas) == 0 {
		d := sceneDiagnostics(p, next, nil)
		if d.Tile || d.Global {
			return ErrSuperseded
		}
		return nil
	}
	for _, area := range b.areas {
		r := area.Intersect(image.Rect(0, 0, p.Width, p.Height))
		changed := 0
		for y := r.Min.Y; y < r.Max.Y; y++ {
			start := 4 * ((p.Height-1-y)*p.Width + r.Min.X)
			for i := start; i < start+4*r.Dx(); i += 4 {
				if pixelDelta(p.Pixels[i:], next.Pixels[i:]) >= 19 {
					changed++
					if changed >= min(9, r.Dx()*r.Dy()) {
						return ErrSuperseded
					}
				}
			}
		}
	}
	return nil
}

// Ask is synchronous even on cancellation: Native drains the worker before
// we allow another Begin. The watcher only reads immutable feed samples.
func (s *Session) infer(ctx context.Context, b visualBasis, region *image.Rectangle, prompt string, limit int) (qwen4.Result, error) {
	return s.watch(ctx, b, func(work context.Context) (qwen4.Result, error) {
		if region == nil {
			return s.stream.Ask(work, prompt, limit)
		}
		return s.stream.AskRegion(work, *region, prompt, limit)
	})
}

func (s *Session) watch(ctx context.Context, b visualBasis, request func(context.Context) (qwen4.Result, error)) (qwen4.Result, error) {
	work, cancel := context.WithCancelCause(ctx)
	// Only prefill can be superseded by a pixel change. A slow comparison
	// must not win a race with the first token or the return of Ask.
	var closed atomic.Bool
	decoding := make(chan struct{})
	finishPrefill := func() {
		if closed.CompareAndSwap(false, true) {
			close(decoding)
		}
	}
	work = qwen4.WithDecodeStart(work, finishPrefill)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			next, update, err := s.stream.Snapshot()
			if err == nil && !closed.Load() {
				if changed := b.check(next); changed != nil && closed.CompareAndSwap(false, true) {
					cancel(changed)
					return
				}
			}
			if err != nil {
				cancel(err)
				return
			}
			select {
			case <-work.Done():
				return
			case <-decoding:
				// Stream.Ask keeps watching foreground revocation throughout decoding.
				return
			case <-update:
			}
		}
	}()
	res, err := request(work)
	finishPrefill()
	<-done
	cancel(nil)
	if ctx.Err() != nil {
		return qwen4.Result{}, ctx.Err()
	}
	if err != nil && err != context.Canceled && err != qwen4.ErrOutput && err != qwen4.ErrLimit && err != qwen4.ErrVerdict {
		return res, err
	}
	if cause := context.Cause(work); cause != context.Canceled {
		return qwen4.Result{}, cause
	}
	// A new pixel sample never invalidates a finished answer. The feed
	// independently revokes the original binding across foreground changes.
	select {
	case <-b.source.Invalid:
		return qwen4.Result{}, ErrSuperseded
	default:
	}
	return res, err
}
