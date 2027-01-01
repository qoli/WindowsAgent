package evidencehttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/invocation"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/realtime"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

// A stand-in for the two-button test form. No desktop driver is installed.
// The test only advances a fixture after a valid button event in the panel.
type panelDriver struct {
	pointeraction.Driver
	index *atomic.Int32
	x, y  int
}

func (p *panelDriver) event(x, y int, want int32) (windowsinput.PointerEvidence, error) {
	if x < 640 || x >= 1920 || y < 432 || y >= 1008 || !p.index.CompareAndSwap(want, want+1) {
		return windowsinput.PointerEvidence{}, errors.New("unexpected panel event")
	}
	p.x, p.y = x, y
	return windowsinput.PointerEvidence{ScreenX: x, ScreenY: y, ScreenWidth: 2560, ScreenHeight: 1440, Backend: windowsinput.BackendSendInputPointer}, nil
}
func (p *panelDriver) ClickScreen(_ context.Context, q windowsinput.ScreenPointerClickRequest) (windowsinput.PointerEvidence, error) {
	if err := q.BeforeButtonDown(); err != nil {
		return windowsinput.PointerEvidence{}, err
	}
	return p.event(q.X, q.Y, 0)
}
func (p *panelDriver) Gesture(_ context.Context, g windowsinput.PointerGesture) (windowsinput.PointerEvidence, error) {
	if err := g.CheckForeground(); err != nil {
		return windowsinput.PointerEvidence{}, err
	}
	var v windowsinput.PointerEvidence
	switch g.Operation {
	case windowsinput.PointerLeftClickOperation:
		if !g.SpringMove || g.Duration != 60*time.Millisecond {
			return v, errors.New("expected spring approach and 60 ms left click")
		}
		return p.event(g.X, g.Y, 0)
	case windowsinput.PointerStateOperation:
		v = windowsinput.PointerEvidence{ScreenX: p.x, ScreenY: p.y, ScreenWidth: 2560, ScreenHeight: 1440, Backend: "getcursorpos-getasynckeystate"}
	case windowsinput.PointerRightClickOperation:
		var err error
		if v, err = p.event(g.X, g.Y, 1); err != nil {
			return v, err
		}
	default:
		return v, errors.New("unsupported test gesture")
	}
	v.Observed = &windowsinput.PointerState{X: p.x, Y: p.y, SampledAt: time.Now()}
	return v, nil
}

// Exercise the production direct pointer request and result codec, with
// only the invocation ledger and the underlying hardware simulated.
func panelHTTP(t *testing.T, index *atomic.Int32, onState func()) string {
	t.Helper()
	ctl, err := pointeraction.NewController(&panelDriver{index: index}, func() (foreground.Info, error) {
		return foreground.Info{ObservedAt: time.Now(), ProcessID: 91, ExecutableName: "Test.exe", ExecutablePath: `C:\Test.exe`}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return replayHTTP(t, "/v1/pointer-inputs/invoke", "windows/direct-pointer-input", rules.WindowsPointerActionRuntimeV1, func(r *http.Request) (any, error) {
		var q pointeraction.DirectClickRequest
		if json.NewDecoder(r.Body).Decode(&q) != nil || q.Validate() != nil {
			return nil, errors.New("invalid pointer request")
		}
		result, err := ctl.ClickDirect(r.Context(), q)
		if err == nil && q.Operation == windowsinput.PointerStateOperation && onState != nil {
			onState()
		}
		return result, err
	})
}

// The simulated driver has already finished when its acceptance is read.
// Each query or concurrent stop sees that same terminal invocation.
func replayHTTP(t *testing.T, endpoint, actionID, runtime string, run func(*http.Request) (any, error)) string {
	t.Helper()
	var mu sync.Mutex
	var v invocation.Invocation
	var path string
	var n int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/rules":
			fmt.Fprint(w, `{"rules":[]}`)
		case r.Method == "POST" && r.URL.Path == endpoint:
			result, err := run(r)
			if err != nil {
				t.Error(err)
				http.Error(w, "panel error", 409)
				return
			}
			n++
			id := fmt.Sprintf("act_panel_%d", n)
			path = "/v1/action-invocations/" + id
			v = invocation.Invocation{InvocationID: id, ActionID: actionID, Runtime: runtime, State: invocation.StateRunning,
				Execution: rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: rules.LifecycleLinear, Interruptible: true},
				Watch:     &invocation.WatchTarget{URL: path + "/events?after=1", AfterCursor: 1, ContentType: "application/x-ndjson"},
				Stop:      &invocation.StopTarget{Method: "POST", URL: path + "/stop"}}
			w.Header().Set("Location", path)
			w.WriteHeader(202)
			json.NewEncoder(w).Encode(v)
			v.State, v.Stop = invocation.StateCompleted, nil
			v.Output, err = json.Marshal(result)
			if err != nil {
				t.Error(err)
			}
		case r.Method == "GET" && r.URL.Path == path:
			json.NewEncoder(w).Encode(v)
		case r.Method == "POST" && path != "" && r.URL.Path == path+"/stop":
			w.WriteHeader(202)
			json.NewEncoder(w).Encode(v)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.Error(w, "wrong route", 404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// These are full Go episodes on the real model, with reverse mTLS and an
// archived panel. The decision includes the completion condition.
func TestNativeQwen4Episode(t *testing.T) {
	for _, verdict := range []string{"YES", "NO", "stop", "identical"} {
		t.Run(verdict, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			srv, c, index, task := panelFixture(t, ctx)
			if verdict == "NO" {
				task.Condition = "The central rectangle is yellow and reads STOP."
				task.Guide += "\nIf the final screen shows PASS but the completion condition is unmet, HANDOFF instead of DONE."
			}
			dir := filepath.Join(t.TempDir(), "episode")
			j, err := realtime.NewJournal(dir)
			if err != nil {
				t.Fatal(err)
			}
			var onState func()
			if verdict == "stop" {
				onState = func() {
					if err := os.WriteFile(filepath.Join(dir, "STOP"), nil, 0600); err != nil {
						t.Error(err)
					}
				}
			}
			connected := make(chan int, 1)
			runtime := realtime.Runtime{Plan: acceptancePlan(t), Device: realtime.WindowsDevice{Peer: acceptancePeer(t, srv), Origin: panelHTTP(t, index, onState)}, RunID: "evr_test", FPS: 15, Stderr: os.Stderr,
				Listening: func() { go func() { connected <- local(srv, "POST", "/v1/evidence/runs/evr_test/connect").Code }() }}
			cfg := realtime.Config{Task: task, Scope: realtime.Scope{Operations: []realtime.Operation{realtime.Click, realtime.Right},
				Region: &realtime.Rect{Left: 740, Top: 512, Right: 1820, Bottom: 928}},
				Limits: realtime.Limits{Actions: 2, Decisions: 6, Repeat: 1, Seconds: 50, MaxAgeMS: 1700}}
			if verdict == "NO" {
				cfg.Limits.Decisions = 3
			}
			if verdict == "identical" {
				runtime.ReuseIdentical = true
				cfg.Scope.Operations = nil
				cfg.Scope.Region = nil
				cfg.Limits.Actions = 0
				cfg.Task.Goal = "Read the blue START panel twice without input."
				question, _, _ := strings.Cut(task.Guide, "\n")
				cfg.Task.Guide = question + "\nRead only. If the central rectangle is not blue START, HANDOFF. If there are no earlier turns, WAIT. If the previous reading was START and the previous action was WAIT, DONE. Otherwise HANDOFF. Never click."
				cfg.Task.Condition = "The central rectangle is blue and reads START."
			}
			a, err := realtime.Run(ctx, cfg, runtime, j)
			if end := j.Close(); end != nil {
				t.Error(end)
			}
			if verdict == "stop" {
				if !errors.Is(err, context.Canceled) || a.End != "halt" || a.Accepted || a.Inputs != 0 || a.Receipts != 0 || index.Load() != 0 || c.hub.Stats().LiveReaders != 0 {
					t.Fatalf("cancellation result %+v, %v", a, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("episode after %d decisions and %d receipts: %v", a.Decisions, a.Receipts, err)
			}
			if <-connected != 200 || c.hub.Stats().LiveReaders != 0 {
				t.Fatal("reader lifecycle")
			}
			if verdict == "identical" {
				expectIdenticalEpisode(t, dir, a, runtime.Plan.Identity().PrefixTokens)
				return
			}
			wantEnd := "model_done"
			if verdict == "NO" {
				wantEnd = "handoff"
			}
			if a.End != wantEnd || a.Proof != nil || a.Accepted || len(a.ByStage) != 4 || a.ByStage[realtime.Stability].Requests != 3 ||
				a.ByStage[realtime.Observe].Requests != 3 || a.ByStage[realtime.Decide].Requests != 3 || a.ByStage[realtime.Locate].Requests != 2 ||
				a.Inputs != 2 || a.Receipts != 2 || index.Load() != 2 || a.Feed.Barriers != 2 || a.Feed.Refreshes != 2 {
				t.Fatalf("unexpected episode: %+v", a)
			}
			for _, file := range []string{"assessment.json", "manifest.json", "events.jsonl"} {
				if st, err := os.Stat(filepath.Join(dir, file)); err != nil || st.Size() == 0 {
					t.Errorf("missing %s", file)
				}
			}
			t.Logf("case %s accepted=%t startup %.1f ms total %.1f ms, %d frames, %d inputs, %d receipts", verdict, a.Accepted, a.StartupMS, a.ElapsedMS, a.Feed.Frames, a.Inputs, a.Receipts)
		})
	}
}

func expectIdenticalEpisode(t *testing.T, dir string, a realtime.Assessment, prefix int) {
	t.Helper()
	if a.End != "model_done" || a.Accepted || a.Proof != nil || a.Waits != 1 || a.Decisions != 2 || a.Receipts != 0 || a.Inputs != 0 || a.Feed.Barriers != 1 {
		t.Fatalf("bad repeat read %+v", a)
	}
	turns := replayTurns(t, dir)
	if len(turns) != 2 || turns[0].Op != realtime.Wait || turns[1].Op != realtime.Done || turns[1].Frame.Sequence <= turns[0].Frame.Sequence ||
		turns[1].Frame.Digest != turns[0].Frame.Digest || !stagedTurn(turns[0]) || !stagedTurn(turns[1]) ||
		turns[1].Branches[0].ReusedImage != turns[0].Frame.Sequence || turns[1].Branches[0].Answer.Reused != 0 ||
		turns[1].Branches[0].VisionMS <= 0 || turns[1].Branches[1].Answer.Reused != prefix {
		t.Fatal("did not reuse a verified identical observation across WAIT")
	}
}

// The production stream can publish new frames between prompts. Only
// the first request of the next turn may bind another image.
func stagedTurn(turn realtime.Turn) bool {
	stages := []realtime.Stage{realtime.Stability, realtime.Observe, realtime.Decide}
	if turn.Op.Pointer() {
		stages = append(stages, realtime.Locate)
	}
	if turn.Op == realtime.Drag {
		stages = append(stages, realtime.Locate)
	}
	if len(turn.StabilityFrames) != 4 || turn.StabilityFrames[3] != turn.Frame {
		return false
	}
	for i, frame := range turn.StabilityFrames {
		if frame.Epoch != turn.Frame.Epoch || frame.Run != turn.Frame.Run || frame.Reader != turn.Frame.Reader ||
			frame.Sequence == 0 || i > 0 && frame.Sequence <= turn.StabilityFrames[i-1].Sequence {
			return false
		}
	}
	if len(turn.Branches) != len(stages) || turn.Reading == "" {
		return false
	}
	for i, stage := range stages {
		if b := turn.Branches[i]; b.Stage != stage || b.Frame != turn.Frame || b.Region != nil {
			return false
		}
	}
	return true
}

func replayTurns(t *testing.T, dir string) []realtime.Turn {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var turns []realtime.Turn
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var record struct {
			Event string
			Data  json.RawMessage
		}
		if json.Unmarshal(line, &record) != nil {
			t.Fatal("invalid trace")
		}
		if record.Event == "turn" {
			var entry struct{ Turn realtime.Turn }
			if json.Unmarshal(record.Data, &entry) != nil {
				t.Fatal("invalid turn")
			}
			turns = append(turns, entry.Turn)
		}
	}
	return turns
}
