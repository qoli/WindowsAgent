package devicesocket

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

const pixelFormat = "BGRX32-bottom-up"

type stream struct {
	*channel
	run, reader string
	last        frameHeader
}

type frameHeader struct {
	Sequence   uint64 `json:"sequence"`
	Epoch      uint64 `json:"epoch"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	CapturedNS int64  `json:"capturedNs"`
	Digest     string `json:"sha256"`
}

func (s *stream) Close(context.Context) error { return s.channel.Close() }

// Every pull is fresh. Both ends of the Unix socket share the host clock.
// Never trust an advertised byte count or allocate before bounding geometry.
func (s *stream) Next(ctx context.Context, opt evidencereader.Options) (evidencepull.Header, error) {
	var out evidencepull.Header
	if err := ctx.Err(); err != nil {
		return out, err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(6 * time.Second)
	}
	if err := s.SetDeadline(deadline); err != nil {
		return out, err
	}
	stop := context.AfterFunc(ctx, func() { s.SetDeadline(time.Now()) })
	defer stop()
	after := time.Now().UnixNano() / 100
	if err := s.send(map[string]uint64{"next": s.last.Sequence + 1}); err != nil {
		return out, err
	}
	var h frameHeader
	if err := s.read(&h); err != nil {
		return out, err
	}
	now := time.Now()
	if h.Sequence != s.last.Sequence+1 || h.Epoch == 0 || h.Epoch < s.last.Epoch ||
		h.CapturedNS/100 <= after || h.CapturedNS > now.UnixNano() ||
		h.Width < 1 || h.Height < 1 || h.Width > videocapture.MaxNativePixels/h.Height ||
		(h.Epoch == s.last.Epoch && (h.Width != s.last.Width || h.Height != s.last.Height)) || len(h.Digest) != 64 {
		return out, ErrProtocol
	}
	pixels := make([]byte, h.Width*h.Height*4)
	if _, err := io.ReadFull(s.r, pixels); err != nil {
		return out, fmt.Errorf("%w: pixels: %w", ErrSocket, err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(pixels)) != h.Digest {
		return out, ErrProtocol
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if opt.MaxAgeMS > 0 && time.Since(time.Unix(0, h.CapturedNS)) > time.Duration(opt.MaxAgeMS)*time.Millisecond {
		return out, ErrProtocol
	}
	s.last = h
	stamp := time.Unix(0, h.CapturedNS).UTC()
	out.Kind, out.RunID, out.ReaderID, out.Sequence = "frame", s.run, s.reader, h.Sequence
	out.ObservedAt, out.ScheduledAt = &stamp, time.Unix(0, after*100).UTC()
	out.Width, out.Height, out.PixelFormat, out.Pixels = h.Width, h.Height, pixelFormat, pixels
	out.After, out.CaptureStarted100ns, out.Selected, out.Ready = after, h.CapturedNS/100, h.CapturedNS/100, now.UnixNano()/100
	out.Bytes, out.SHA256 = len(pixels), h.Digest
	out.Source = &videocapture.Source{Epoch: h.Epoch, Monitor: s.reader, Width: h.Width, Height: h.Height, StartedAt: stamp, ReadyAt: now.UTC(), SystemRelativeTime: h.CapturedNS / 100}
	return out, nil
}
