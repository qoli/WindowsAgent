package qwen4

import (
	"context"
	"crypto/sha256"
	"fmt"
	"image"

	"github.com/qoli/WindowsAgent/internal/videocapture"
)

// AskRegion uses top-left native coordinates on the active pin. The result
// identifies the crop separately from its full Evidence parent. Both views
// share one feature buffer, so switching views always needs a cold encode.
func (s *Stream) AskRegion(ctx context.Context, r image.Rectangle, prompt string, limit int) (Result, error) {
	return s.region(ctx, r, prompt, limit, false)
}
func (s *Stream) AskCell(ctx context.Context, r image.Rectangle, prompt string, limit int) (Result, error) {
	return s.region(ctx, r, prompt, limit, true)
}
func (s *Stream) region(ctx context.Context, r image.Rectangle, prompt string, limit int, cell bool) (Result, error) {
	if err := s.check(); err != nil {
		return Result{}, err
	}
	p := s.active
	if r.Empty() || !r.In(image.Rect(0, 0, p.Width, p.Height)) || p.PixelFormat != videocapture.PixelFormatBGRX32BottomUp || len(p.Pixels) != 4*p.Width*p.Height {
		return Result{}, ErrRequest
	}
	stride := 4 * r.Dx()
	pixels := make([]byte, stride*r.Dy())
	for i := 0; i < r.Dy(); i++ {
		start := 4 * ((p.Height-r.Max.Y+i)*p.Width + r.Min.X)
		copy(pixels[i*stride:], p.Pixels[start:start+stride])
	}
	o := evidenceObservation(p.Header)
	o.Width, o.Height, o.pixels = r.Dx(), r.Dy(), pixels
	o.Digest = fmt.Sprintf("%x", sha256.Sum256(pixels))
	s.session.identify(o)
	s.session.current = o
	s.previous = nil
	res, err := s.ask(ctx, prompt, limit, cell)
	s.previous = nil
	if s.active != nil {
		full := evidenceObservation(p.Header)
		s.session.identify(full)
		s.session.current = full
		s.session.basis = &full.Frame
	}
	return res, err
}
