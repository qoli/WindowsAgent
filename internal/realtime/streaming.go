package realtime

import (
	"context"
	"image"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/qwen4"
)

// A question may depend on a scoped workspace and on additional crops.
// Motion outside them must not continuously cancel a static task.
type visualBasis struct {
	source *evidencereader.Sample
	areas  []image.Rectangle
	motion *Rect
}

func (s *Session) basis(t *Turn, region *image.Rectangle) visualBasis {
	b := visualBasis{source: t.Sample, motion: s.scope.Motion}
	if r := s.scope.Region; r != nil && s.scope.Keyboard == nil {
		b.areas = append(b.areas, image.Rect(r.Left, r.Top, r.Right, r.Bottom))
	}
	for _, branch := range t.Branches {
		if branch.Stage == Zoom && branch.Region != nil && (t.Grid == nil || !branch.Region.In(t.Grid.Region)) {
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
		d := sceneDiagnostics(p, next, b.motion)
		if d.Tile || d.Global && b.motion == nil {
			return ErrSuperseded
		}
		return nil
	}
	for _, area := range b.areas {
		r := area.Intersect(image.Rect(0, 0, p.Width, p.Height))
		for y := r.Min.Y; y < r.Max.Y; y++ {
			start := 4 * ((p.Height-1-y)*p.Width + r.Min.X)
			for i := start; i < start+4*r.Dx(); i += 4 {
				if pixelDelta(p.Pixels[i:], next.Pixels[i:]) >= 19 {
					return ErrSuperseded
				}
			}
		}
	}
	return nil
}

// Ask is synchronous even on cancellation: Native drains the worker before
// we allow another Begin. The watcher only reads immutable feed samples.
func (s *Session) infer(ctx context.Context, b visualBasis, region *image.Rectangle, prompt string, limit int) (qwen4.Result, error) {
	work, cancel := context.WithCancelCause(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			next, update, err := s.stream.Snapshot()
			if err == nil {
				err = b.check(next)
			}
			if err != nil {
				cancel(err)
				return
			}
			select {
			case <-work.Done():
				return
			case <-update:
			}
		}
	}()
	var res qwen4.Result
	var err error
	if region == nil {
		res, err = s.stream.Ask(work, prompt, limit)
	} else {
		res, err = s.stream.AskRegion(work, *region, prompt, limit)
	}
	cancel(nil)
	<-done
	if ctx.Err() != nil {
		return qwen4.Result{}, ctx.Err()
	}
	if err != nil && err != context.Canceled && err != qwen4.ErrOutput && err != qwen4.ErrLimit {
		return res, err
	}
	if cause := context.Cause(work); cause != context.Canceled {
		return qwen4.Result{}, cause
	}
	// Also cover a worker that returned success just as a replacement arrived.
	next, _, failure := s.stream.Snapshot()
	if failure == nil {
		failure = b.check(next)
	}
	if failure != nil {
		return qwen4.Result{}, failure
	}
	return res, err
}
