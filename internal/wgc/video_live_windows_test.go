//go:build windows && amd64

package wgc

import (
	"context"
	"errors"
	"hash/crc32"
	"io"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/videocapture"
)

// This acceptance target needs a continuously updating primary monitor.
// Measure the real producer without an encoder, a network or a test overlay.
// Only counters leave the callback. Pixels stay in this process.
func TestWGCNative30FPSLive(t *testing.T) {
	if os.Getenv("WINDOWS_AGENT_WGC_30FPS_TEST") != "1" {
		t.Skip("requires opt-in and a signed-in session with continuous display updates")
	}
	c, err := New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := c.CloseVideo(); err != nil {
			t.Error(err)
		}
	}()
	const seconds, fps = 10, 30
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	plan := videocapture.Schedule{RecordingFPS: 1, LiveRates: func() []int { return []int{fps} }}
	var lifecycle videoTestLifecycle
	var first time.Time
	var sequence uint64
	var stamp, firstAge int64
	var previous []byte
	var checksum uint32
	var latencies []int64
	var slots, events, changes, late, ahead int
	gaps := make(map[string]int)
	err = c.Run(ctx, plan, &lifecycle, func(_ context.Context, tick videocapture.Tick, sample videocapture.Sample) error {
		if slots == seconds*fps {
			return nil // A later in-flight copy may drain after cancellation.
		}
		elapsed := time.Since(tick.At)
		if err := sample.ValidateCapture(tick); err != nil {
			return err
		}
		if slots == 0 {
			first = tick.At
		}
		if !tick.Live || tick.Index != slots%fps || tick.At != first.Add(videocapture.Offset(slots, fps)) {
			return errors.New("unexpected native capture schedule")
		}
		slots++
		if slots == seconds*fps {
			cancel()
		}
		f := sample.Frame
		if f == nil {
			gaps[sample.Stage]++
			return nil
		}
		now, err := videocapture.Counter100ns()
		if err != nil {
			return err
		}
		src := f.Source
		if src == nil || f.Sequence != sequence+1 || src.SystemRelativeTime <= stamp || src.CaptureSlot != tick.At {
			return errors.New("invalid native frame provenance")
		}
		sequence, stamp = f.Sequence, src.SystemRelativeTime
		if tick.Index == 0 {
			events++ // ValidateCapture already checked the recording pixels.
		}
		if f.NativeError != "" {
			gaps["native_readback"]++
			return nil
		}
		if f.CaptureStarted100ns <= 0 || f.CaptureStarted100ns > now || src.Width <= 0 || src.Height <= 0 ||
			src.Width > videocapture.MaxNativePixels/src.Height || len(f.NativePixels) != src.Width*src.Height*4 {
			return errors.New("invalid native clock or layout")
		}
		if len(latencies) == 0 {
			firstAge = (now - stamp) / 10
		}
		if stamp > now {
			ahead++
		}
		if elapsed > time.Second/fps {
			late++
		}
		latencies = append(latencies, elapsed.Microseconds())
		if previous != nil && crc32.ChecksumIEEE(previous) != checksum {
			return errors.New("native pixels were overwritten after delivery")
		}
		next := crc32.ChecksumIEEE(f.NativePixels)
		if previous != nil && next != checksum {
			changes++
		}
		previous, checksum = f.NativePixels, next
		return nil
	})
	t.Logf("slots=%d native=%d eventProjections=%d pixelChanges=%d gaps=%v", slots, len(latencies), events, changes, gaps)
	if n := len(latencies); n > 0 {
		slices.Sort(latencies)
		t.Logf("slotToCallbackUs p99=%d max=%d late=%d firstAgeUs=%d compositorAhead=%d",
			latencies[(n-1)*99/100], latencies[n-1], late, firstAge, ahead)
	}
	if err != nil {
		t.Fatal(err)
	}
	if c.video.mtaCookie == 0 || lifecycle.starts != 1 || lifecycle.stops != 1 || events != seconds || len(latencies) != seconds*fps {
		t.Fatalf("native 30 FPS acceptance incomplete, lifecycle=%+v", lifecycle)
	}
}

type videoTestLifecycle struct{ starts, stops int }

func (l *videoTestLifecycle) Start() error { l.starts++; return nil }
func (l *videoTestLifecycle) Stop()        { l.stops++ }

func TestVideoApartmentLifetime(t *testing.T) {
	c := &Capturer{captureGate: make(chan struct{}, 1)}
	if err := c.CloseVideo(); err != nil {
		t.Fatal(err)
	}
	if err := c.video.start(); err != nil {
		t.Fatal(err)
	}
	defer c.CloseVideo()
	first := c.video.mtaCookie
	if err := c.video.start(); err != nil || first == 0 || c.video.mtaCookie != first {
		t.Fatalf("MTA reference was not reused: %v", err)
	}
	c.captureGate <- struct{}{}
	err := c.CloseVideo()
	<-c.captureGate
	if err == nil || c.video.mtaCookie != first {
		t.Fatal("released MTA during capture")
	}
	if err := c.CloseVideo(); err != nil || c.video.mtaCookie != 0 {
		t.Fatalf("MTA reference was not released: %v", err)
	}
	if err := c.CloseVideo(); err != nil {
		t.Fatalf("closing twice: %v", err)
	}
}
