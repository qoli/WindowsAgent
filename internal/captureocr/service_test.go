package captureocr

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/artifact"
	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/rules"
)

func TestFrameAgePrecedesForegroundAndInference(t *testing.T) {
	s := &Service{foreground: func() (foreground.Info, error) {
		t.Fatal("observed foreground for invalid frame")
		return foreground.Info{}, nil
	}}
	for _, at := range []time.Time{time.Now().Add(-maxAge), time.Now().Add(time.Minute)} {
		if err := s.check(context.Background(), &artifact.Metadata{CreatedAt: at}, rules.Identity{}); !errors.Is(err, ErrStale) {
			t.Fatal(err)
		}
	}
}

func TestCropAdmissionTracksWorkerLimits(t *testing.T) {
	for _, tc := range []struct {
		runtime       string
		width, height int
		ok            bool
	}{
		{rules.PpOcrTextRegionsWorkerRuntimeV1, 320, 512, true},
		{rules.PpOcrTextRegionsWorkerRuntimeV1, 320, 513, false},
		{rules.PpOcrWorkerRuntimeV1, 500, 256, true},
		{rules.PpOcrWorkerRuntimeV1, 500, 257, false},
		{rules.PpOcrWorkerRuntimeV1, 100, 1025, false},
		{"other", 10, 10, false},
	} {
		if validCrop(capture.PixelRegion{Width: tc.width, Height: tc.height}, tc.runtime) != tc.ok {
			t.Error(tc)
		}
	}
}
