package qwen4

import (
	"context"
	"errors"
	"io"
	"sync/atomic"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
)

// ErrModelTransport means a remote inference lost its connection before a
// complete answer arrived. It never describes the frame or input transport.
var ErrModelTransport = errors.New("MODEL_API_TRANSPORT")

// Engine owns inference for one episode. Implementations share Stream's
// binding checks, frame handles, barriers and cancellation.
type Engine interface {
	OpenStream(context.Context, evidencereader.FrameStream, StreamOptions, evidencereader.ValidateBinding) (*Stream, error)
	Close()
}

func (p *Plan) StartEngine(ctx context.Context, stderr io.Writer) (Engine, error) {
	return p.Start(ctx, stderr)
}

// Image is an immutable bottom-up BGRX frame, borrowed for Generate.
type Image struct {
	Width, Height int
	Pixels        []byte
}

// ImageRequest preserves text placement and temporal order without exposing
// the Evidence reader, foreground metadata or dispatch authority.
type ImageRequest struct {
	System        string
	Before, After string
	Images        []Image
	Limit         int
}

type ImageGenerator interface {
	Generate(context.Context, ImageRequest) (Answer, error)
	Close()
}

type imageEngine struct {
	ImageGenerator
	claimed atomic.Bool
	key     uint64
	current Image
}

func NewImageEngine(g ImageGenerator) Engine { return &imageEngine{ImageGenerator: g} }

func (e *imageEngine) Close() {
	e.current = Image{}
	e.ImageGenerator.Close()
}

func (e *imageEngine) OpenStream(ctx context.Context, r evidencereader.FrameStream, opt StreamOptions, validate evidencereader.ValidateBinding) (*Stream, error) {
	if opt.ReuseIdentical {
		return nil, ErrRequest
	}
	if !e.claimed.CompareAndSwap(false, true) {
		return nil, ErrBusy
	}
	return openStream(ctx, r, opt, validate, e)
}

func (e *imageEngine) ask(ctx context.Context, b branch) (Answer, error) {
	// Once the first request returns, session.infer releases its pixel slice.
	// Keep only the pinned frame for subsequent branches on that same handle.
	if b.image != nil {
		e.current = Image{b.image.width, b.image.height, b.image.pixels}
		e.key = b.key
	} else if !b.warm || e.key != b.key || e.current.Pixels == nil {
		return Answer{}, ErrStale
	}
	req := ImageRequest{After: b.prompt, Limit: b.limit}
	if b.decision != nil {
		req.System = b.decision.System
		req.Before = b.decision.Prefix + b.decision.Current
		req.After = b.decision.AfterImage
	}
	if b.stability != nil {
		for _, o := range b.stability.earlier {
			req.Images = append(req.Images, Image{o.Width, o.Height, o.pixels})
		}
	}
	req.Images = append(req.Images, e.current)
	return e.Generate(ctx, req)
}
