package evidencehttp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/keybinding"
	"github.com/qoli/WindowsAgent/internal/realtime"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

// The recording advances one frame per simulated press, independently
// of which key the model chose. No keyboard or desktop is accessed.
type recordedKeys struct {
	windowsinput.Driver
	index *atomic.Int32
}

func (k recordedKeys) Press(_ context.Context, req windowsinput.PressRequest) (windowsinput.Evidence, error) {
	code := map[string]uint16{"Key_9": 10, "Key_7": 8, "Key_Backspace": 14}[req.Key]
	if code == 0 || req.Hold != 60*time.Millisecond || k.index.Load() >= 4 {
		return windowsinput.Evidence{}, fmt.Errorf("unexpected fixture input %s", req.Key)
	}
	k.index.Add(1)
	return windowsinput.Evidence{Key: req.Key, HoldMS: req.Hold.Milliseconds(), Backend: windowsinput.BackendSendInputScanCode, ScanCode: code}, nil
}

func keyboardReplayHTTP(t *testing.T, index *atomic.Int32) string {
	t.Helper()
	ctl, err := inputaction.NewController(keybinding.Registry{}, recordedKeys{index: index}, func() (foreground.Info, error) {
		return foreground.Info{ObservedAt: time.Now(), ProcessID: 91, ExecutableName: "Test.exe", ExecutablePath: `C:\Test.exe`}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return replayHTTP(t, "/v1/key-inputs/invoke", "windows/direct-key-input", rules.WindowsKeyActionRuntimeV1, func(r *http.Request) (any, error) {
		var q inputaction.DirectPressRequest
		if json.NewDecoder(r.Body).Decode(&q) != nil || q.Operation != "press" || q.Validate() != nil {
			return nil, errors.New("invalid keyboard request")
		}
		return ctl.PressDirect(r.Context(), q)
	})
}

// Use the same wrong-digit archive as the pointer test. Omit the delayed
// duplicate frames and exercise the complete keyboard-only Go episode.
func TestNativeQwen4KeyboardRecovery(t *testing.T) {
	root := os.Getenv("QWEN4_RECOVERY_DIR")
	if os.Getenv("QWEN4_NATIVE_ACCEPTANCE") != "1" || root == "" {
		t.Skip("requires private recovery replay and exclusive M2 Ultra")
	}
	const w, h = 768, 576
	var frames [][]byte
	for _, i := range []int{1, 3, 5, 7, 9} {
		frames = append(frames, replayPixels(t, filepath.Join(root, fmt.Sprintf("read-%02d.png", i)), w, h))
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	srv, control, index := replaySource(t, ctx, w, h, frames)
	connected := make(chan int, 1)
	rt := realtime.Runtime{Plan: acceptanceGrid(t, w, h), Peer: acceptancePeer(t, srv), Origin: keyboardReplayHTTP(t, index), RunID: "evr_test", FPS: 15, Stderr: os.Stderr,
		Listening: func() { go func() { connected <- local(srv, "POST", "/v1/evidence/runs/evr_test/connect").Code }() }}
	cfg := realtime.Config{
		Task: realtime.Task{
			Goal: "Display 97 in Calculator.",
			Guide: `Transcribe the number in the top white display of the Calculator. Digits only.
Build 97 from left to right. Only the current display counts. Each digit appends at the right end.
If unclear, blocked or Calculator is missing, HANDOFF. If unchanged after input, WAIT once then HANDOFF if still unchanged.
If exactly 97, DONE. A lone 0 is empty. For empty or a correct prefix, PRESS only the first missing digit.
A nonzero number must start with 9. If it does not start with 9, or has a wrong or extra digit, remove the last digit first using PRESS Key_Backspace. Never append to a wrong number.`,
			Condition: "The white Calculator number display shows exactly 97.",
		},
		Scope: realtime.Scope{Foregrounds: []realtime.Target{{Executable: "Test.exe", PID: 91}}, Operations: []realtime.Operation{realtime.Press},
			Keyboard: &realtime.KeyboardScope{Keys: []string{"Key_7", "Key_9", "Key_Backspace"}}},
		Limits: realtime.Limits{Actions: 4, Decisions: 8, Repeat: 1, Seconds: 50, MaxAgeMS: 1700},
	}
	dir := filepath.Join(t.TempDir(), "episode")
	j, err := realtime.NewJournal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, err := realtime.Run(ctx, cfg, rt, j)
	if end := j.Close(); end != nil {
		t.Error(end)
	}
	turns := replayTurns(t, dir)
	for _, x := range turns {
		t.Logf("frame %d reading %q proposed %s %s", x.Frame.Sequence, x.Reading, x.Op, x.Keys)
	}
	if err != nil || !a.Accepted || a.Proof == nil || a.Proof.Verdict != "YES" || a.Proof.Answer.Reused != 0 || a.Inputs != 4 || a.Receipts != 4 ||
		a.Feed.Refreshes != 4 || a.Feed.Barriers != 4 || index.Load() != 4 || len(turns) != 5 || control.hub.Stats().LiveReaders != 0 || <-connected != 200 {
		t.Fatalf("keyboard replay ended %s after %d decisions, %d receipts, accepted=%v: %v", a.End, a.Decisions, a.Receipts, a.Accepted, err)
	}
	for i, reading := range []string{"0", "7", "0", "9", "97"} {
		x := turns[i]
		want := []realtime.KeySequence{"Key_9", "Key_Backspace", "Key_9", "Key_7", ""}[i]
		if x.Reading != reading || x.Keys != want || len(x.Branches) != 2 || x.Branches[0].Stage != realtime.Read || x.Branches[1].Stage != realtime.Decide ||
			(i < 4 && x.Op != realtime.Press) || (i == 4 && x.Op != realtime.Done) {
			t.Fatalf("unexpected keyboard turn %d", i+1)
		}
	}
	t.Logf("keyboard proof %s, %.1f ms with startup", a.Proof.Verdict, a.ElapsedMS)
}
