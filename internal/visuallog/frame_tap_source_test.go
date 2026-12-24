package visuallog

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/frametap"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

type fakeTapReader struct {
	frame videocapture.Frame
	err   error
}

func (f fakeTapReader) Latest(context.Context, time.Time) (videocapture.Frame, error) {
	return f.frame, f.err
}
func (fakeTapReader) Close() error { return nil }

func TestFrameTapSourceEncodesCurrentFrameWithoutHTTP(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second)
	pixels := make([]byte, 1920*1080*4)
	for offset := 0; offset < len(pixels); offset += 4 {
		pixels[offset], pixels[offset+1], pixels[offset+2], pixels[offset+3] = 30, 20, 10, 255
	}
	reader := fakeTapReader{frame: videocapture.Frame{Sequence: 7, ScheduledAt: at, ObservedAt: at, ForegroundExecutable: "Game.exe", Width: 1920, Height: 1080, PixelFormat: videocapture.PixelFormatBGRX32BottomUp, Pixels: pixels}}
	source, err := NewFrameTapSource(reader, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	source.now = func() time.Time { return at.Add(time.Second) }
	frame, err := source.Latest(context.Background(), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := jpeg.DecodeConfig(bytes.NewReader(frame.Content))
	if err != nil || decoded.Width != 1920 || decoded.Height != 1080 || frame.ForegroundRevision != 7 {
		t.Fatalf("frame=%+v jpeg=%+v err=%v", frame, decoded, err)
	}
}

func TestFrameTapSourcePreservesNoNewFrame(t *testing.T) {
	source, _ := NewFrameTapSource(fakeTapReader{err: frametap.ErrNoNewFrame}, 3*time.Second)
	if _, err := source.Latest(context.Background(), time.Time{}); !errors.Is(err, ErrNoNewEvidenceFrame) {
		t.Fatalf("error=%v", err)
	}
}

func TestVisualLogRetainsFrameWhenForegroundLookupFailed(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second)
	reader := fakeTapReader{frame: videocapture.Frame{Sequence: 1, ScheduledAt: at, ObservedAt: at, ForegroundError: "no window", Width: 1920, Height: 1080, PixelFormat: videocapture.PixelFormatBGRX32BottomUp, Pixels: make([]byte, frametap.PixelBytes)}}
	source, err := NewFrameTapSource(reader, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	source.now = func() time.Time { return at }
	frame, err := source.Latest(context.Background(), time.Time{})
	if err != nil || len(frame.Content) == 0 {
		t.Fatalf("JPEG missing: %v", err)
	}
	fg := (Runner{}).request(frame, "observation", nil).Foreground
	if fg.Available == nil || *fg.Available || fg.Revision != 0 || fg.ExecutableName != "" {
		t.Fatalf("foreground=%+v", fg)
	}
}

type latestTap struct{ fakeTapReader }

func (r *latestTap) Latest(ctx context.Context, after time.Time) (videocapture.Frame, error) {
	if !r.frame.ScheduledAt.After(after) {
		return videocapture.Frame{}, frametap.ErrNoNewFrame
	}
	return r.fakeTapReader.Latest(ctx, after)
}

func TestStaleTapCountsOnceAndFreshSlotResumes(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	old := now.Add(-time.Minute)
	reader := &latestTap{}
	reader.frame = videocapture.Frame{ScheduledAt: old, ObservedAt: old, Sequence: 1}
	source, err := NewFrameTapSource(reader, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	source.now = func() time.Time { return now }
	config, _ := ParseConfig([]byte(validConfigJSON()))
	describer := &fakeDescriber{description: Description{Text: "A foreground window appears on the screen above the taskbar.", ModelID: config.Model.ID}}
	appender := new(fakeAppender)
	r := Runner{Config: config, Frames: source, Describer: describer, Events: appender, SessionID: "session", InstanceID: "instance"}
	var cursor time.Time
	for i := 0; i < 4; i++ {
		res, err := r.observe(context.Background(), &cursor)
		if err != nil || (res.Dropped != nil) != (i == 0) || !cursor.Equal(old) || describer.calls != 0 || len(appender.requests) != 0 {
			t.Fatalf("poll %d: %+v cursor=%v err=%v", i, res, cursor, err)
		}
	}
	reader.frame = videocapture.Frame{ScheduledAt: now, ObservedAt: now, Sequence: 2, ForegroundExecutable: "Fixture.exe", Width: 1920, Height: 1080, PixelFormat: videocapture.PixelFormatBGRX32BottomUp, Pixels: make([]byte, frametap.PixelBytes)}
	res, err := r.observe(context.Background(), &cursor)
	if err != nil || res.Event == nil || !cursor.Equal(now) || describer.calls != 1 || len(appender.requests) != 1 {
		t.Fatalf("fresh: %+v %v", res, err)
	}
}
