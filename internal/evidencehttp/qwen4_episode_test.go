package evidencehttp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
		case r.Method == "POST" && r.URL.Path == "/v1/pointer-inputs/invoke":
			var q pointeraction.DirectClickRequest
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.Validate() != nil {
				t.Error("invalid request")
				http.Error(w, "invalid", 400)
				return
			}
			result, err := ctl.ClickDirect(r.Context(), q)
			if err != nil {
				t.Error(err)
				http.Error(w, "panel error", 409)
				return
			}
			if q.Operation == windowsinput.PointerStateOperation && onState != nil {
				onState()
			}
			n++
			id := fmt.Sprintf("act_panel_%d", n)
			path = "/v1/action-invocations/" + id
			v = invocation.Invocation{InvocationID: id, ActionID: "windows/direct-pointer-input", Runtime: rules.WindowsPointerActionRuntimeV1, State: invocation.StateRunning,
				Watch: &invocation.WatchTarget{URL: path + "/events?after=1", AfterCursor: 1, ContentType: "application/x-ndjson"}}
			w.Header().Set("Location", path)
			w.WriteHeader(202)
			json.NewEncoder(w).Encode(v)
			v.State = invocation.StateCompleted
			v.Output, err = json.Marshal(result)
			if err != nil {
				t.Error(err)
			}
		case r.Method == "GET" && r.URL.Path == path:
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
// archived panel. The negative condition never enters the decision prompts.
func TestNativeQwen4Episode(t *testing.T) {
	for _, verdict := range []string{"YES", "NO", "stop"} {
		t.Run(verdict, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			srv, c, index, task := panelFixture(t, ctx)
			if verdict == "NO" {
				task.Condition = "The central rectangle is blue and reads START."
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
			runtime := realtime.Runtime{Plan: acceptancePlan(t), Peer: acceptancePeer(t, srv), Origin: panelHTTP(t, index, onState), RunID: "evr_test", FPS: 15, Stderr: os.Stderr,
				Listening: func() { go func() { connected <- local(srv, "POST", "/v1/evidence/runs/evr_test/connect").Code }() }}
			cfg := realtime.Config{Task: task, Scope: realtime.Scope{Foregrounds: []realtime.Target{{Executable: "Test.exe", PID: 91}}, Operations: []realtime.Operation{realtime.Click, realtime.Right},
				Region: &realtime.Rect{Left: 740, Top: 512, Right: 1820, Bottom: 928}},
				Limits: realtime.Limits{Actions: 2, Decisions: 6, Repeat: 1, Seconds: 50, MaxAgeMS: 1700}}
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
			if <-connected != 200 || c.hub.Stats().LiveReaders != 0 || a.End != "model_done" || a.Proof == nil || a.Proof.Verdict != verdict || a.Accepted != (verdict == "YES") ||
				a.Inputs != 2 || a.Receipts != 2 || index.Load() != 2 || a.Feed.Barriers != 2 || a.Feed.Refreshes != 2 || a.Proof.Answer.Reused != 0 {
				t.Fatalf("unexpected episode: %+v", a)
			}
			for _, file := range []string{"assessment.json", "manifest.json", "proof.png", "events.jsonl"} {
				if st, err := os.Stat(filepath.Join(dir, file)); err != nil || st.Size() == 0 {
					t.Errorf("missing %s", file)
				}
			}
			t.Logf("verified %s accepted=%t startup %.1f ms total %.1f ms, %d frames, %d inputs, %d receipts", verdict, a.Accepted, a.StartupMS, a.ElapsedMS, a.Feed.Frames, a.Inputs, a.Receipts)
		})
	}
}
