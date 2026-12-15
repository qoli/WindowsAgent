package frametap

import (
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/videocapture"
)

func TestHeaderForegroundTransitions(t *testing.T) {
	header := make([]byte, HeaderBytes)
	at := time.Now().UTC().Truncate(time.Second)
	f := videocapture.Frame{ScheduledAt: at, ObservedAt: at, Sequence: 7}
	for _, name := range []string{"Game.exe", "", "CrashReporter.exe"} {
		f.ForegroundExecutable = name
		f.ForegroundError = ""
		if name == "" {
			f.ForegroundError = "no foreground window"
		}
		encodeHeader(header, f)
		slot, err := decodeSlot(header)
		if err != nil || slot.ForegroundExecutable != name || slot.ForegroundError != f.ForegroundError {
			t.Fatalf("slot=%+v err=%v", slot, err)
		}
	}
	header[68] = 1
	if _, err := decodeSlot(header); err == nil {
		t.Fatal("accepted contradictory metadata")
	}
}
