//go:build windows && amd64

package mfvideo_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidence"
	"github.com/qoli/WindowsAgent/internal/mfvideo"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

// A missing first slot shifts the MP4 origin. A bright frame at exactly 1s
// and dark adjacent frames make a silent off-by-one error visible.
func TestSparseRecordingTiming(t *testing.T) {
	if os.Getenv("WINDOWS_AGENT_MF_TIMELINE_TEST") != "1" {
		t.Skip("set WINDOWS_AGENT_MF_TIMELINE_TEST=1 for the native codec test")
	}
	for fps := 1; fps <= videocapture.MaxFPS; fps++ {
		t.Run(fmt.Sprintf("%dfps", fps), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cfg := evidence.Config{SchemaVersion: 3, ModuleID: "test/evidence", Kind: "evidence-recorder", Runtime: evidence.RuntimeID, TargetExecutable: "Game.exe",
				Recording: evidence.RecordingConfig{Width: 1920, Height: 1080, FramesPerSecond: uint32(fps), SegmentSeconds: 5, Codec: "h264", Container: "mp4", Bitrate: 4_000_000},
				FrameTap:  evidence.FrameTapConfig{Name: "Local\\WindowsAgent.Evidence.Fixture.v1"}, MaxRangeSeconds: 60}
			root := t.TempDir()
			store, err := evidence.OpenStore(root, cfg, evidence.EncoderFactoryFunc(func(path string, format evidence.VideoFormat) (evidence.SegmentEncoder, error) {
				return mfvideo.NewEncoder(path, mfvideo.Format(format))
			}))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close(ctx)
			start := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
			dark, light := make([]byte, 1920*1080*4), make([]byte, 1920*1080*4)
			for i := range light {
				light[i] = 255
			}
			for i := 0; i <= 2*fps; i++ {
				at := start.Add(videocapture.Offset(i, fps))
				s := videocapture.Sample{ScheduledAt: at, RunID: "fixture"}
				if i == 1 || i > 0 && i == fps-1 || i == fps || i == fps+1 || i == 2*fps {
					pixels := dark
					if i == fps {
						pixels = light
					}
					s.Frame = &videocapture.Frame{
						Source:   &videocapture.Source{CaptureSlot: at, StartedAt: at, ReadyAt: at, Epoch: 1, Width: 1920, Height: 1080, SystemRelativeTime: int64(i)},
						Sequence: uint64(i), ScheduledAt: at, ObservedAt: at, ForegroundExecutable: "Game.exe",
						PixelFormat: videocapture.PixelFormatBGRX32BottomUp, Width: 1920, Height: 1080, Pixels: pixels,
					}
				} else {
					s.Stage, s.Err = "test_gap", fmt.Errorf("missing slot %d", i)
				}
				if _, err = store.Append(ctx, s); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.Close(ctx); err != nil {
				t.Fatal(err)
			}
			sheet, err := store.CreateContactSheet(ctx, evidence.ContactSheetSpec{From: start, Columns: 3, Rows: 1, IntervalSeconds: 1}, mfvideo.NewDecoder())
			if err != nil {
				t.Fatal(err)
			}
			img, err := jpeg.Decode(bytes.NewReader(sheet.Content))
			if err != nil {
				t.Fatal(err)
			}
			for i := 1; i <= 2; i++ {
				red, _, _, _ := img.At(evidence.ContactSheetTileWidth*i+240, 135).RGBA()
				if (i == 1) != (red > 0x8000) {
					t.Fatalf("wrong pixels at second %d (%d)", i, red)
				}
			}
			// Slot two is intentionally empty at rates above 3 FPS.
			if fps > 3 {
				files, err := filepath.Glob(filepath.Join(root, "segments", "*", "*", "*", "*", "*.mp4"))
				if err != nil || len(files) != 1 {
					t.Fatal("expected a single committed MP4", err)
				}
				missing := videocapture.Offset(1, fps).Truncate(100 * time.Nanosecond)
				seen := false
				err = mfvideo.NewDecoder().Decode(ctx, files[0], []time.Duration{missing}, func(time.Duration, image.Image) error { seen = true; return nil })
				if err == nil || seen {
					t.Fatal("decoder supplied a manufactured frame at a gap")
				}
			}
		})
	}
}
