package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/invocation"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

func noRecord(string, any) error { return nil }

const testLocation = "/v1/action-invocations/act_fixture"

func exampleInvocation() invocation.Invocation {
	return invocation.Invocation{InvocationID: "act_fixture", ActionID: pointerID, Runtime: rules.WindowsPointerActionRuntimeV1, State: "RUNNING",
		Watch: &invocation.WatchTarget{URL: testLocation + "/events?after=13", ContentType: "application/x-ndjson", AfterCursor: 13}, Stop: &invocation.StopTarget{Method: "POST", URL: testLocation + "/stop"}}
}
func testWindows(t *testing.T, fn http.HandlerFunc) *Windows {
	t.Helper()
	srv := httptest.NewServer(fn)
	t.Cleanup(srv.Close)
	w, err := NewWindows(srv.URL, noRecord)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	return w
}

func TestWindowsDirectInputWithoutRuleCatalog(t *testing.T) {
	for _, origin := range []string{"https://example.com/path", "http://x?a=1", "http://user@host", "file:///tmp/test", "nope", ""} {
		if _, err := NewWindows(origin, noRecord); err != ErrOrigin {
			t.Errorf("allowed %q", origin)
		}
	}
	if _, err := privateDial(context.Background(), "tcp", "203.0.113.2:8787"); err != ErrOrigin {
		t.Fatal(err)
	}
	p := fixtureSample(1, 1, nil)
	p.Source.RuleStatus, p.Source.RuleID, p.Source.Generation = "matched", "Fixture.exe", strings.Repeat("a", 64)
	w := testWindows(t, func(_ http.ResponseWriter, r *http.Request) { t.Error(r.URL.Path) })
	if err := w.Preflight(context.Background(), p.Header, Press); err != nil {
		t.Fatal(err)
	}
}

func TestUnmatchedLiteralInputSkipsRuleInventory(t *testing.T) {
	w := testWindows(t, func(_ http.ResponseWriter, r *http.Request) { t.Error(r.URL.Path) })
	if err := w.Preflight(context.Background(), fixtureSample(1, 1, nil).Header, Press); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsDispatchContract(t *testing.T) {
	for _, mode := range []string{"CLICK", "RIGHT", "MOVE", "MOVE-profile", "MOVE-button", "MOVE-backend", "MOVE-missing", "MOVE-held", "DRAG", "DRAG-profile", "DRAG-origin", "DRAG-duration", "DRAG-down", "DRAG-missing", "missing-field", "point", "identity", "pressed", "bad-accept", "foreign-id", "wrong-command", "watch-changed", "bad-state", "failure", "cursor", "missing-readback", "malformed", "redirect", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			p := fixtureSample(5, 1, make(chan struct{}))
			c := Call{Protocol: ToolProtocol, ID: "one", Op: Right, Point: Point{0, 220}, Guard: reference(p.Header)}
			if mode == "CLICK" {
				c.Op = Click
			}
			end, hold := c.Point, uint32(60)
			if strings.HasPrefix(mode, "MOVE") {
				c.Op = Move
				hold = 0
			}
			if strings.HasPrefix(mode, "DRAG") {
				c.Op = Drag
				c.SpringDrag = mode == "DRAG" || mode == "DRAG-profile"
				c.To = Point{650, 0}
				c.DurationMS = 1375 // A non-default duration must survive transport.
				end, hold = c.To, 0
			}
			var posts, polls, stops atomic.Int32
			w := testWindows(t, func(w http.ResponseWriter, r *http.Request) {
				v := exampleInvocation()
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/pointer-inputs/invoke":
					posts.Add(1)
					if mode == "bad-state" {
						v.State = "UNKNOWN"
					}
					var q pointeraction.DirectClickRequest
					if json.NewDecoder(r.Body).Decode(&q) != nil || q.Validate() != nil || q.SpringMove != (c.Op == Click || c.Op == Move || c.Op == Drag) || q.ExpectedForeground != identity(p.Header) || q.HoldMS != hold || q.X == nil || *q.X != 0 || q.Y == nil || *q.Y != 220 || (q.Operation == "right-click") != (c.Op == Right) {
						t.Error("bad pointer request")
					}
					if c.Op == Move && q.Operation != "move" {
						t.Error("expected move")
					}
					if c.Op == Drag && (q.Operation != "drag" || q.SpringDrag != c.SpringDrag || q.DurationMS != c.DurationMS || q.ToX == nil || *q.ToX != end.X || q.ToY == nil || *q.ToY != end.Y) {
						t.Error("bad drag")
					}
					if mode == "redirect" {
						http.Redirect(w, r, "/bad", 307)
						return
					}
					path := testLocation
					if mode == "bad-accept" {
						path += "/oops"
					}
					w.Header().Set("Location", path)
					w.WriteHeader(202)
				case "GET " + testLocation:
					if polls.Add(1) == 1 && mode == "RIGHT" {
						json.NewEncoder(w).Encode(v)
						return
					}
					v.State = "COMPLETED"
					out := pointeraction.DirectClickResult{SpringMove: c.Op == Click || c.Op == Move || c.Op == Drag, SchemaVersion: 1, Foreground: identity(p.Header), Operation: "right-click", Button: "RIGHT", Backend: "sendinput-pointer", CoordinateSpace: "native-primary-screen", ScreenX: 0, ScreenY: 220, ScreenWidth: p.Width, ScreenHeight: p.Height, HoldMS: 60, Observed: &windowsinput.PointerState{Y: 220, SampledAt: time.Now()}}
					if c.Op == Move {
						out.Operation, out.Backend, out.Button, out.HoldMS = "move", "setcursorpos", "", 0
					}
					if c.Op == Drag {
						v.Diagnostics = json.RawMessage(`{"drag":{"steps":[{"event":"leftUp","ok":true}]}}`)
						out.SpringDrag = c.SpringDrag && mode != "DRAG-profile"
						out.Operation, out.Button, out.DurationMS, out.HoldMS = "drag", "LEFT", c.DurationMS, 0
						out.ScreenX, out.ScreenY = end.X, end.Y
						out.Observed.X, out.Observed.Y = end.X, end.Y
					}
					switch mode {
					case "MOVE-profile":
						out.SpringMove = false
					case "MOVE-button":
						out.Button = "LEFT"
					case "MOVE-backend":
						out.Backend = "sendinput-pointer"
					case "MOVE-missing":
						out.Observed = nil
					case "MOVE-held":
						out.Observed.LeftDown = true
					case "DRAG-origin":
						out.ScreenX, out.ScreenY = c.Point.X, c.Point.Y
						out.Observed.X, out.Observed.Y = c.Point.X, c.Point.Y
					case "DRAG-duration":
						out.DurationMS++
					case "DRAG-down":
						out.Observed.LeftDown = true
					case "DRAG-missing":
						out.Observed = nil
					case "CLICK":
						out.Operation = "click"
						out.Button = "LEFT"
						out.Observed = nil
					case "point":
						out.ScreenY++
					case "identity":
						out.Foreground.ProcessID++
					case "pressed":
						out.Observed.MiddleDown = true
					case "foreign-id":
						v.InvocationID = "act_other"
					case "watch-changed":
						v.Watch.AfterCursor++
						v.Watch.URL = testLocation + "/events?after=14"
					case "wrong-command":
						v.Runtime = "other"
					case "failure":
						v.State = invocation.StateFailed
					case "cursor":
						out.Observed.X++
					case "missing-readback":
						out.Observed = nil
					case "malformed":
						fmt.Fprint(w, `{"state":"FAILED","state":"COMPLETED"}`)
						return
					}
					v.Output, _ = json.Marshal(out)
					if mode == "missing-field" {
						v.Output = []byte(strings.Replace(string(v.Output), `"screenX":0,`, "", 1))
					}
				case "POST " + testLocation + "/stop":
					stops.Add(1)
					w.WriteHeader(202)
				default:
					t.Error(r.URL.Path)
					http.Error(w, "bad route", 404)
					return
				}
				json.NewEncoder(w).Encode(v)
			})
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			var terminal invocation.Invocation
			w.record = func(event string, data any) error {
				if event == "input.result" {
					terminal = data.(invocation.Invocation)
				}
				return nil
			}
			accepted := 0
			result, err := w.Dispatch(ctx, p.Header, c, func(a Submission) error {
				if a.Call != c || a.Invocation != "act_fixture" {
					t.Fatal("acceptance mismatch")
				}
				accepted++
				if mode == "cancel" {
					cancel()
				}
				return nil
			})
			if c.Op == Drag && (!strings.Contains(string(terminal.Diagnostics), "leftUp") || (err != nil && terminal.Output != nil)) {
				t.Fatal(terminal)
			}
			if posts.Load() != 1 {
				t.Fatalf("input sent %d times", posts.Load())
			}
			if mode == "CLICK" || mode == "RIGHT" || mode == "DRAG" || mode == "MOVE" {
				if err != nil || accepted != 1 || result.Call != c || result.Invocation != "act_fixture" || result.State != "COMPLETED" || w.cursor == nil || *w.cursor != end {
					t.Fatalf("missing receipt %+v %v", result, err)
				}
			} else if err == nil {
				t.Fatal("accepted invalid response")
			}
			if mode == "cancel" && (!errors.Is(err, context.Canceled) || stops.Load() != 1) {
				t.Fatal("missing bounded stop", err)
			}
		})
	}
}

func TestWindowsPreflightChecksReadback(t *testing.T) {
	p := fixtureSample(1, 1, nil)
	w := testWindows(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/v1/rules" {
			fmt.Fprint(w, `{"rules":[]}`)
			return
		}
		v := exampleInvocation()
		if r.Method == "POST" {
			var q pointeraction.DirectClickRequest
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.Validate() != nil || q.Operation != "state" {
				t.Error("expected state only")
			}
			w.Header().Set("Location", testLocation)
			w.WriteHeader(202)
		} else {
			v.State = "COMPLETED"
			v.Output, _ = json.Marshal(pointeraction.DirectClickResult{SchemaVersion: 1, Foreground: identity(p.Header), Operation: "state", Backend: "getcursorpos-getasynckeystate", CoordinateSpace: "native-primary-screen", ScreenWidth: p.Width, ScreenHeight: p.Height, Observed: &windowsinput.PointerState{SampledAt: time.Now()}})
		}
		json.NewEncoder(w).Encode(v)
	})
	if err := w.Preflight(context.Background(), p.Header, Click); err != nil {
		t.Fatal(err)
	}
	w.cursor = &Point{40, 50}
	if err := w.Preflight(context.Background(), p.Header, Right); err != nil {
		t.Fatal(err)
	}
}
