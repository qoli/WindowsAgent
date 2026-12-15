//go:build windows && amd64

package frametap_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/frametap"
	"github.com/qoli/WindowsAgent/internal/videocapture"
	"github.com/qoli/WindowsAgent/internal/visuallog"
)

func TestSharedFramesAcrossForegroundTransitions(t *testing.T) {
	name := fmt.Sprintf("Local\\WindowsAgent.Evidence.Test%d.v1", os.Getpid())
	writer, err := frametap.CreatePublisher(name)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	reader, err := frametap.OpenReader(name)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	source, err := visuallog.NewFrameTapSource(reader, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var cursor time.Time
	pixels := make([]byte, frametap.PixelBytes)
	at := time.Now().UTC().Truncate(time.Second).Add(-4 * time.Second)
	for i, exe := range []string{"Launcher.exe", "GAME.EXE", "CrashReporter.exe", "", "explorer.exe"} {
		f := videocapture.Frame{ScheduledAt: at.Add(time.Duration(i) * time.Second), ObservedAt: time.Now().UTC(), Sequence: uint64(i + 1), ForegroundExecutable: exe, Width: frametap.Width, Height: frametap.Height, Pixels: pixels, PixelFormat: videocapture.PixelFormatBGRX32BottomUp}
		if exe == "" {
			f.ForegroundError = "no foreground window"
		}
		if err = writer.Publish(context.Background(), f); err != nil {
			t.Fatal(err)
		}
		frame, err := source.Latest(context.Background(), cursor)
		if err != nil || frame.ForegroundExecutable != exe || len(frame.Content) == 0 || !frame.ScheduledAt.Equal(f.ScheduledAt) {
			t.Fatalf("slot %d: exe=%q err=%v", i, frame.ForegroundExecutable, err)
		}
		cursor = frame.ScheduledAt
	}
}
