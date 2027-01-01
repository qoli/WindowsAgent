package qwen4

import (
	"bytes"
	"context"
	"slices"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
)

const StabilityFrames = 4

// StabilityWindow contains four actual captures, oldest first. Only the
// last is the current observation and may be used by later requests.
type StabilityWindow [StabilityFrames]*evidencereader.Sample

type stabilityInput struct {
	earlier [StabilityFrames - 1]*observation
	// A nonzero index points to the last byte-identical frame in this window.
	duplicateOf [StabilityFrames - 1]int
	visionMS    float64
}

// AskStability is one independent multi-image question. It participates in
// the same cancellation and worker-drain path as other stream requests.
func (s *Stream) AskStability(ctx context.Context, frames StabilityWindow, prompt string, limit int) (Result, error) {
	if err := s.check(); err != nil {
		return Result{}, err
	}
	last := s.active
	if frames[StabilityFrames-1] != last || s.session.current == nil ||
		last.Source == nil || last.Invalid == nil || last.Kind != "frame" {
		return Result{}, ErrStale
	}
	window := new(stabilityInput)
	for i, p := range frames {
		if p == nil || p.Source == nil || p.Sequence == 0 || p.Kind != "frame" ||
			p.Width != last.Width || p.Height != last.Height || p.PixelFormat != last.PixelFormat ||
			len(p.Pixels) != 4*p.Width*p.Height || p.SHA256 == "" ||
			i > 0 && (p.Sequence <= frames[i-1].Sequence || p.Source.SystemRelativeTime < frames[i-1].Source.SystemRelativeTime) {
			return Result{}, ErrRequest
		}
		if p.Invalid != last.Invalid || p.RunID != last.RunID || p.ReaderID != last.ReaderID ||
			p.Source.Epoch != last.Source.Epoch || p.Source.Monitor != last.Source.Monitor || p.Source.HDR != last.Source.HDR ||
			p.Source.PID != last.Source.PID || p.ForegroundExecutable != last.ForegroundExecutable ||
			p.ForegroundPath != last.ForegroundPath || p.Source.RuleStatus != last.Source.RuleStatus ||
			p.Source.RuleID != last.Source.RuleID || p.Source.Generation != last.Source.Generation {
			return Result{}, ErrChanged
		}
		if i < len(window.earlier) {
			o := evidenceObservation(p.Header)
			s.session.identify(o)
			window.earlier[i] = o
		}
	}
	if s.reuseIdentical {
		for i := range window.earlier {
			for j := len(frames) - 1; j > i; j-- {
				if frames[i].SHA256 == frames[j].SHA256 && bytes.Equal(frames[i].Pixels, frames[j].Pixels) {
					window.duplicateOf[i] = j
					break
				}
			}
		}
	}
	return s.ask(ctx, branch{prompt: prompt, limit: limit, independent: true, stability: window})
}

func (t *tokenizer) stabilityPrompt(text string, limit int) ([]int, error) {
	if err := t.validatePrompt(text, limit); err != nil {
		return nil, err
	}
	start := slices.Index(t.prefix, startVision)
	if start < 0 {
		return nil, ErrPrompt
	}
	ids := slices.Clone(t.prefix)
	for range StabilityFrames - 1 {
		ids = append(t.encode(ids, "\n"), t.prefix[start:]...)
	}
	return append(t.encode(ids, "\n"+text), t.suffix...), nil
}

// Strata reads one SVE1 record per vision block, in exactly the same order
// as the image keys. Leave only the newest image in the resident buffer.
func (n *Native) encodeStability(g generation) error {
	size := len(n.features)
	for i, o := range g.stability.earlier {
		if g.stability.duplicateOf[i] != 0 {
			continue
		}
		if err := n.visionRecord(o.Width, o.Height, o.pixels, g.features[i*size:(i+1)*size]); err != nil {
			return err
		}
	}
	if im := g.image; im != nil {
		if err := n.visionRecord(im.width, im.height, im.pixels, n.features); err != nil {
			return err
		}
	}
	// Keep all four records and keys, including when the fourth record
	// was already resident from the previous verified observation.
	copy(g.features[(StabilityFrames-1)*size:], n.features)
	for i, j := range g.stability.duplicateOf {
		if j != 0 {
			copy(g.features[i*size:(i+1)*size], g.features[j*size:(j+1)*size])
		}
	}
	return nil
}
