package qwen4

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

var (
	ErrSource  = errors.New("QWEN4_SOURCE_UNAVAILABLE")
	ErrReplay  = errors.New("QWEN4_REPLAY_INVALID")
	ErrNoFrame = errors.New("EVIDENCE_NO_FRAME")
	ErrGap     = errors.New("EVIDENCE_GAP")
)

// Source is fixed before startup. Replay is always distinguished from a
// real Windows observation. The two modes cannot be mixed within a session.
type Source struct {
	peer   *evidencereader.Peer
	root   string
	reader interface {
		Next(context.Context, evidencereader.Options) (evidencepull.Header, error)
		Close(context.Context) error
	}
}

func Live(peer *evidencereader.Peer) *Source { return &Source{peer: peer} }

func Replay(root string) (*Source, error) {
	if !exists(root, true) {
		return nil, ErrReplay
	}
	return &Source{root: root}, nil
}

func (s *Source) mode() string {
	if s.root != "" {
		return "replay"
	}
	return "evidence"
}

func (s *Source) close(ctx context.Context) error {
	if s.reader == nil {
		return nil
	}
	r := s.reader
	s.reader = nil
	return r.Close(ctx)
}

// Frame identifies exactly one inference input. Encoding work may be
// deferred, but its pixels must never be rebound to another observation.
type Frame struct {
	Handle   string               `json:"handle"`
	Width    int                  `json:"width"`
	Height   int                  `json:"height"`
	Digest   string               `json:"sha256"`
	Evidence *evidencepull.Header `json:"evidence,omitempty"`
	File     string               `json:"replayFile,omitempty"`
}

type observation struct {
	Frame
	pixels []byte
	key    uint64
	warm   bool
}

func (s *Source) read(ctx context.Context, req Request, verify bool) (*observation, error) {
	if s.root != "" {
		if req.File == "" || req.Fresh || req.MaxAgeMS != nil || req.WaitMS != nil {
			return nil, ErrRequest
		}
		return replay(s.root, req.File)
	}
	if s.reader == nil {
		return nil, ErrSource
	}
	if req.File != "" {
		return nil, ErrRequest
	}
	opt := evidencereader.Options{Fresh: req.Fresh || verify, WaitMS: 2000, MaxAgeMS: 500}
	if req.MaxAgeMS != nil {
		opt.MaxAgeMS = *req.MaxAgeMS
	}
	if req.WaitMS != nil {
		opt.WaitMS = *req.WaitMS
	}
	h, err := s.reader.Next(ctx, opt)
	if err != nil {
		return nil, err
	}
	o := evidenceObservation(h)
	switch h.Kind {
	case "gap":
		return o, ErrGap
	case "empty":
		return o, ErrNoFrame
	case "frame":
		return o, nil
	default:
		return nil, evidencereader.ErrProtocol
	}
}

func evidenceObservation(h evidencepull.Header) *observation {
	pixels := h.Pixels
	h.Pixels = nil
	return &observation{Frame: Frame{Evidence: &h, Width: h.Width, Height: h.Height, Digest: h.SHA256}, pixels: pixels}
}

// Offline input is restricted to regular PNG/JPEG files immediately in
// the launch-time directory. There are no file paths on the live protocol.
func replay(root, file string) (*observation, error) {
	if file == "" || file == "." || file == ".." || len(file) > 255 || strings.ContainsAny(file, "/\\:\x00") || file != filepath.Base(file) {
		return nil, ErrReplay
	}
	path := filepath.Join(root, file)
	st, err := os.Lstat(path)
	const maxFile = 48 << 20
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > maxFile {
		return nil, ErrReplay
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, ErrReplay
	}
	defer f.Close()
	if now, err := f.Stat(); err != nil || !os.SameFile(st, now) {
		return nil, ErrReplay
	}
	b, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil || int64(len(b)) != st.Size() {
		return nil, ErrReplay
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(b))
	w, h := cfg.Width, cfg.Height
	if err != nil || (kind != "jpeg" && kind != "png") || w < 1 || h < 1 || w > videocapture.MaxNativePixels/h {
		return nil, ErrReplay
	}
	im, _, err := image.Decode(bytes.NewReader(b))
	if err != nil || im.Bounds().Dx() != w || im.Bounds().Dy() != h {
		return nil, ErrReplay
	}
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(rgba, rgba.Bounds(), im, im.Bounds().Min, draw.Src)
	if !rgba.Opaque() {
		return nil, ErrReplay
	}
	bgrx := make([]byte, 4*w*h)
	for y := range h {
		src := rgba.Pix[y*rgba.Stride:][:4*w]
		dst := bgrx[(h-y-1)*w*4:][:4*w]
		for x := 0; x < 4*w; x += 4 {
			dst[x], dst[x+1], dst[x+2], dst[x+3] = src[x+2], src[x+1], src[x], 255
		}
	}
	return &observation{Frame: Frame{File: file, Width: w, Height: h, Digest: fmt.Sprintf("%x", sha256.Sum256(bgrx))}, pixels: bgrx}, nil
}
