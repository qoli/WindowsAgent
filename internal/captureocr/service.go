// Package captureocr recognizes a caller-selected rectangle of one committed
// native PNG using the foreground Rule's existing DirectML worker profiles.
// It has no capturer, Action executor, model path or caller-supplied pixels.
package captureocr

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"strings"
	"sync"
	"time"

	"github.com/qoli/WindowsAgent/internal/artifact"
	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/ocrworker"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
)

const (
	maxAge       = 7 * time.Second
	maxInference = 4500 * time.Millisecond
	maxFXPixels  = 262144 // ImageFx.cs, per input image
)

var (
	ErrPreset   = errors.New("capture OCR preset unavailable")
	ErrInvalid  = errors.New("invalid capture OCR request or rectangle")
	ErrBusy     = errors.New("capture OCR is busy")
	ErrStale    = errors.New("capture OCR frame expired")
	ErrFocus    = errors.New("foreground no longer matches the captured process")
	ErrSource   = errors.New("capture OCR requires a matching native PNG and matched Rule")
	ErrProfile  = errors.New("capture OCR profile unavailable")
	ErrWorker   = errors.New("DirectML OCR worker unavailable")
	ErrEvidence = errors.New("DirectML OCR worker evidence mismatch")
)

type Request struct {
	ExpectedRule      rules.Identity      `json:"expectedRule"`
	ExpectedProcessID uint32              `json:"expectedProcessId"`
	SHA256            string              `json:"sha256"`
	RuntimeProfile    string              `json:"runtimeProfile"`
	Preset            string              `json:"preset,omitempty"`
	Region            capture.PixelRegion `json:"region"`
}

type Result struct {
	CaptureID      string                       `json:"captureId"`
	SHA256         string                       `json:"sha256"`
	Rule           rules.Identity               `json:"rule"`
	ProcessID      uint32                       `json:"processId"`
	RuntimeProfile string                       `json:"runtimeProfile"`
	Preset         string                       `json:"preset,omitempty"`
	Region         capture.PixelRegion          `json:"region"`
	Detection      *ocrworker.TextRegionsResult `json:"detection,omitempty"`
	Line           *ocrworker.Result            `json:"line,omitempty"`
}

type Service struct {
	store      *artifact.Store
	rules      *rules.Store
	worker     ocrworker.Recognizer
	foreground func() (foreground.Info, error)
	gate       sync.Mutex
	frame      *frame
	closed     bool
}

type frame struct {
	id, sha string
	decoded image.Image
	pin     *rules.Snapshot
	expiry  *time.Timer
}

func (s *Service) Close() error {
	s.gate.Lock()
	defer s.gate.Unlock()
	s.closed = true
	return s.release()
}

func (s *Service) release() error {
	if s.frame == nil {
		return nil
	}
	old := s.frame
	s.frame = nil
	old.expiry.Stop()
	return old.pin.Close()
}

func New(store *artifact.Store, ruleStore *rules.Store, worker ocrworker.Recognizer, observe func() (foreground.Info, error)) *Service {
	return &Service{store: store, rules: ruleStore, worker: worker, foreground: observe}
}

func (r Request) validate() error {
	b := r.Region
	if r.ExpectedRule.Validate() != nil || r.ExpectedProcessID == 0 || !ruleinventory.ValidHash(r.SHA256) ||
		r.RuntimeProfile == "" || len(r.RuntimeProfile) > 128 || len(r.Preset) > 63 || b.Left < 0 || b.Top < 0 || b.Width < 1 || b.Height < 1 ||
		b.Width > 4096 || b.Height > 2048 || b.Width*b.Height > 2_000_000 {
		return ErrInvalid
	}
	return nil
}

// In addition to the worker's RGB frame limit, the detector resizes to
// width 1280 and supports at most 2048 rows after padding.
func validCrop(b capture.PixelRegion, runtime string) bool {
	switch runtime {
	case rules.PpOcrWorkerRuntimeV1:
		return b.Height <= 1024 && b.Width*b.Height <= 128_000
	case rules.PpOcrTextRegionsWorkerRuntimeV1:
		return b.Height*1280 <= b.Width*2048
	}
	return false
}

func (s *Service) check(ctx context.Context, m *artifact.Metadata, expected rules.Identity) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if age := time.Since(m.CreatedAt); age < 0 || age >= maxAge {
		return ErrStale
	}
	fg, err := s.foreground()
	if err != nil || fg.Validate() != nil || !foreground.IdentityOf(m.Foreground).Matches(fg) {
		return ErrFocus
	}
	res, err := s.rules.Resolve(fg.ExecutableName)
	if err != nil || res.Status != rules.StatusMatched || res.SchemaVersion != rules.SchemaVersion {
		return ErrSource
	}
	actual := rules.Identity{ID: res.ID, Generation: res.Generation}
	if actual != expected {
		return &rules.GenerationConflict{Expected: expected, Actual: actual}
	}
	return nil
}

func (s *Service) Read(ctx context.Context, requestID, id string, r Request) (*Result, error) {
	if err := r.validate(); err != nil {
		return nil, err
	}
	if s == nil || s.store == nil || s.rules == nil || s.worker == nil || s.foreground == nil {
		return nil, ErrWorker
	}
	if !s.gate.TryLock() {
		return nil, ErrBusy
	}
	defer s.gate.Unlock()
	if s.closed {
		return nil, ErrWorker
	}
	ctx, cancel := context.WithTimeout(ctx, maxInference)
	defer cancel()
	m, content, err := s.store.ReadContent(ctx, id)
	if err != nil {
		return nil, err
	}
	if m.Profile != capture.ProfileNativePNG || m.Format != "png" || m.SHA256 != r.SHA256 ||
		m.Rule.Status != rules.StatusMatched || m.Rule.SchemaVersion != rules.SchemaVersion ||
		!strings.EqualFold(m.Rule.ID, m.Foreground.ExecutableName) {
		return nil, ErrSource
	}
	if m.Foreground.ProcessID != r.ExpectedProcessID {
		return nil, ErrFocus
	}
	if actual := (rules.Identity{ID: m.Rule.ID, Generation: m.Rule.Generation}); actual != r.ExpectedRule {
		return nil, &rules.GenerationConflict{Expected: r.ExpectedRule, Actual: actual}
	}
	b := r.Region
	if b.Left > m.Width-b.Width || b.Top > m.Height-b.Height {
		return nil, ErrInvalid
	}
	if err = s.check(ctx, m, r.ExpectedRule); err != nil {
		return nil, err
	}
	ctx, stop := context.WithDeadline(ctx, m.CreatedAt.Add(maxAge))
	defer stop()
	f, err := s.load(ctx, m, content, r.ExpectedRule)
	if err != nil {
		return nil, err
	}
	profile, err := f.pin.Profile(r.RuntimeProfile)
	if err != nil {
		return nil, ErrProfile
	}
	if !validCrop(b, profile.Runtime) {
		return nil, ErrInvalid
	}
	input := ocrworker.Request{
		Snapshot: f.pin, RequestID: requestID, ArtifactID: fmt.Sprintf("%s:%d:%d:%d:%d", id, b.Left, b.Top, b.Width, b.Height),
		CapturedAt: m.CreatedAt.UTC().Truncate(time.Microsecond), Width: b.Width, Height: b.Height,
		CharacterConstraint: ocrworker.CharacterConstraintNone,
	}
	if r.Preset != "" {
		input.FX, err = f.pin.CaptureFX(profile.ID, r.Preset)
		if err != nil {
			return nil, ErrPreset
		}
		if len(input.FX.Detection) > 0 && b.Width*b.Height > maxFXPixels {
			return nil, ErrInvalid
		}
	}
	input.RGB = pixels(f.decoded, b)
	if err = s.check(ctx, m, r.ExpectedRule); err != nil {
		return nil, err
	}
	out := &Result{CaptureID: id, SHA256: m.SHA256, Rule: r.ExpectedRule, ProcessID: m.Foreground.ProcessID, Region: b, RuntimeProfile: profile.ID, Preset: r.Preset}
	if err = s.recognize(ctx, profile, input, out); err != nil {
		return nil, err
	}
	if err = s.check(ctx, m, r.ExpectedRule); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Service) recognize(ctx context.Context, p rules.RuntimeProfile, in ocrworker.Request, out *Result) error {
	var evidence ocrworker.Evidence
	lines := 1
	if p.Runtime == rules.PpOcrTextRegionsWorkerRuntimeV1 {
		d, err := s.worker.DetectTextRegions(ctx, p.RuleID, p.ID, in)
		if err != nil {
			return workerError(ctx, err)
		}
		models := d.Models
		if d.RequestID != in.RequestID || models.Provider != "DirectML" || models.AdapterIndex != 0 ||
			models.DetectionArtifactID != p.ArtifactID || models.RecognitionArtifactID == "" ||
			models.DetectionInputWidth != 1280 || models.RecognitionInputWidth != 480 || models.RecognitionInputHeight != 48 {
			return ErrEvidence
		}
		out.Detection, evidence, lines = &d, d.Evidence, len(d.Regions)
	} else {
		line, err := s.worker.Recognize(ctx, p.RuleID, p.ID, in)
		if err != nil {
			return workerError(ctx, err)
		}
		if line.RequestID != in.RequestID || line.Model.Provider != "DirectML" || line.Model.AdapterIndex != 0 ||
			line.Model.ArtifactID != p.ArtifactID || line.Model.InputWidth != 480 || line.Model.InputHeight != 48 {
			return ErrEvidence
		}
		out.Line, evidence = &line, line.Evidence
	}
	if evidence.Preprocessing.Verify(in.FX, lines) != nil || evidence.ArtifactID != in.ArtifactID || !evidence.CapturedAt.Equal(in.CapturedAt) ||
		evidence.Width != in.Width || evidence.Height != in.Height || evidence.RGBSHA256 != fmt.Sprintf("%x", sha256.Sum256(in.RGB)) {
		return ErrEvidence
	}
	return nil
}

func workerError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("%w: %v", ErrWorker, err)
}

// The gate protects one verified frame and its pinned worker profiles.
// ReadContent still verifies the PNG on every request. The current Rule and
// foreground are rechecked before and after every independent inference.
// Never reuse inference results, extend the original TTL or read "latest".
func (s *Service) load(ctx context.Context, m *artifact.Metadata, data []byte, expected rules.Identity) (*frame, error) {
	if f := s.frame; f != nil && f.id == m.ID && f.sha == m.SHA256 {
		return f, f.pin.CheckExpected(&expected)
	}
	if err := s.release(); err != nil {
		return nil, fmt.Errorf("%w: %v", rules.ErrInvalidSelection, err)
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width != m.Width || config.Height != m.Height || config.Width > 8192 || config.Height > 8192 || config.Width*config.Height > 16_777_216 {
		return nil, ErrSource
	}
	snap, err := s.rules.Pin(ctx, m.Rule.ID)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", rules.ErrInvalidSelection, err)
	}
	if err = snap.CheckExpected(&expected); err != nil {
		_ = snap.Close()
		return nil, err
	}
	im, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		_ = snap.Close()
		return nil, ErrSource
	}
	f := &frame{id: m.ID, sha: m.SHA256, decoded: im, pin: snap}
	s.frame = f
	f.expiry = time.AfterFunc(time.Until(m.CreatedAt.Add(maxAge)), func() {
		s.gate.Lock()
		defer s.gate.Unlock()
		if s.frame == f {
			_ = s.release()
		}
	})
	return f, nil
}

func pixels(im image.Image, b capture.PixelRegion) []byte {
	crop := image.NewNRGBA(image.Rect(0, 0, b.Width, b.Height))
	draw.Draw(crop, crop.Bounds(), im, image.Pt(b.Left, b.Top), draw.Src)
	rgb := make([]byte, b.Width*b.Height*3)
	for i, j := 0, 0; i < len(crop.Pix); i, j = i+4, j+3 {
		copy(rgb[j:j+3], crop.Pix[i:i+3])
	}
	return rgb
}
