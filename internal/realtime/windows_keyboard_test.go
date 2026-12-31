package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptrace"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/invocation"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

func keyInvocation() invocation.Invocation {
	v := exampleInvocation()
	v.ActionID, v.Runtime = "windows/direct-key-input", rules.WindowsKeyActionRuntimeV1
	v.Execution = rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: rules.LifecycleLinear, Interruptible: true}
	return v
}

func TestWindowsRejectsHybridCommandsBeforeDispatch(t *testing.T) {
	p := fixtureSample(9, 1, make(chan struct{}))
	w := testWindows(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid input reached the Windows host")
		http.Error(w, "unexpected", http.StatusBadRequest)
	})
	for _, mutate := range []func(*Call){
		func(c *Call) { c.Point.X = 1 },
		func(c *Call) { c.Op = Click },
		func(c *Call) { c.Keys = "Key_A Key_W" },
		func(c *Call) { c.HoldMS++ },
		func(c *Call) { c.Text = "x" },
		func(c *Call) { c.Characters = 1 },
		func(c *Call) { c.Guard.Epoch++ },
		func(c *Call) { c.Protocol = "" },
		func(c *Call) { c.Op = "KEYDOWN" },
	} {
		c := Call{Protocol: ToolProtocol, ID: "k", Guard: reference(p.Header), Op: Press, KeyInput: KeyInput{Keys: "Key_W", HoldMS: 60}}
		mutate(&c)
		if _, err := w.Dispatch(context.Background(), p.Header, c, recorded); err != ErrReceipt {
			t.Errorf("invalid call passed dispatch: %+v, %v", c, err)
		}
	}
}

func TestCancelHoldWhileAcceptanceIsInTransit(t *testing.T) {
	written := make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) { close(written) },
	})
	var posts, stops atomic.Int32
	w := testWindows(t, func(w http.ResponseWriter, r *http.Request) {
		v := keyInvocation()
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/key-inputs/invoke":
			posts.Add(1)
			<-written
			cancel()
			w.Header().Set("Location", testLocation)
		case "POST " + testLocation + "/stop":
			stops.Add(1)
			v.State, v.Stop = invocation.StateCancelled, nil
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
		w.WriteHeader(202)
		json.NewEncoder(w).Encode(v)
	})
	p := fixtureSample(9, 1, make(chan struct{}))
	c := Call{Protocol: ToolProtocol, ID: "k", Guard: reference(p.Header), Op: Hold, KeyInput: KeyInput{Keys: "Key_W", HoldMS: 8000}}
	var accepted string
	_, err := w.Dispatch(ctx, p.Header, c, func(s Submission) error {
		accepted = s.Invocation
		return nil
	})
	if !errors.Is(err, context.Canceled) || accepted != "act_fixture" || posts.Load() != 1 || stops.Load() != 1 {
		t.Fatalf("lost an in-flight hold: %v, accepted=%q, stops=%d", err, accepted, stops.Load())
	}
}

func TestWindowsKeyboardAdapter(t *testing.T) {
	p := fixtureSample(9, 1, make(chan struct{}))
	const scan = windowsinput.BackendSendInputScanCode
	for _, tc := range []struct {
		line string
		req  inputaction.DirectPressRequest
		out  inputaction.DirectPressResult
	}{
		{"PRESS Key_Backspace", inputaction.DirectPressRequest{Operation: "press", Key: "Key_Backspace", HoldMS: 60},
			inputaction.DirectPressResult{Operation: "press", Key: "Key_Backspace", HoldMS: 60, Backend: scan, ScanCode: 14}},
		{"PRESS Key_Pause", inputaction.DirectPressRequest{Operation: "press", Key: "Key_Pause", HoldMS: 60},
			inputaction.DirectPressResult{Operation: "press", Key: "Key_Pause", HoldMS: 60, Backend: "sendinput-vk-pause"}},
		{"CHORD Key_LeftControl Key_A", inputaction.DirectPressRequest{Operation: "chord", Keys: []string{"Key_LeftControl", "Key_A"}, HoldMS: 60},
			inputaction.DirectPressResult{Operation: "chord", HoldMS: 60, Backend: scan, Keys: []inputaction.KeyReceipt{{Key: "Key_LeftControl", Backend: scan, ScanCode: 29}, {Key: "Key_A", Backend: scan, ScanCode: 30}}}},
		{"HOLD 30000 Key_RightControl Key_W", inputaction.DirectPressRequest{Operation: "hold", Keys: []string{"Key_RightControl", "Key_W"}, HoldMS: 30000},
			inputaction.DirectPressResult{Operation: "hold", HoldMS: 30000, Backend: scan, Keys: []inputaction.KeyReceipt{{Key: "Key_RightControl", Backend: scan, ScanCode: 29, Extended: true}, {Key: "Key_W", Backend: scan, ScanCode: 17}}}},
		{`TEXT "a 😀好 "`, inputaction.DirectPressRequest{Operation: "text", Text: "a 😀好 "},
			inputaction.DirectPressResult{Operation: "text", Characters: 5, Backend: "sendinput-unicode"}},
	} {
		t.Run(tc.line, func(t *testing.T) {
			d, err := parseDecision(tc.line)
			if err != nil {
				t.Fatal(err)
			}
			tc.req.SchemaVersion, tc.out.SchemaVersion = 1, 1
			tc.req.ExpectedForeground, tc.out.Foreground = identity(p.Header), identity(p.Header)
			var posts, inventories atomic.Int32
			w := testWindows(t, func(w http.ResponseWriter, r *http.Request) {
				v := keyInvocation()
				switch r.Method + " " + r.URL.Path {
				case "GET /v1/rules":
					inventories.Add(1)
					fmt.Fprint(w, `{"rules":[]}`)
					return
				case "POST /v1/key-inputs/invoke":
					posts.Add(1)
					var req inputaction.DirectPressRequest
					dec := json.NewDecoder(r.Body)
					dec.DisallowUnknownFields()
					if dec.Decode(&req) != nil || req.Validate() != nil || !reflect.DeepEqual(req, tc.req) {
						t.Errorf("wrong request %+v", req)
					}
					w.Header().Set("Location", testLocation)
					w.WriteHeader(202)
				case "GET " + testLocation:
					v.State, v.Stop = invocation.StateCompleted, nil
					v.Output, _ = json.Marshal(tc.out)
				default:
					t.Errorf("unexpected route %s", r.URL.Path)
				}
				json.NewEncoder(w).Encode(v)
			})
			ctx := context.Background()
			prev := Point{3, 4}
			w.cursor = &prev
			if err := w.Preflight(ctx, p.Header, d.Op); err != nil {
				t.Fatal(err)
			}
			c := Call{Protocol: ToolProtocol, ID: "k", Guard: reference(p.Header), Op: d.Op, KeyInput: d.KeyInput}
			n := 0
			got, err := w.Dispatch(ctx, p.Header, c, func(a Submission) error {
				n++
				if a.Call != c || a.Invocation != "act_fixture" {
					t.Fatal("acceptance mismatch")
				}
				return nil
			})
			if err != nil || n != 1 || posts.Load() != 1 || inventories.Load() != 0 || got.Call != c || got.State != "COMPLETED" || w.cursor != &prev {
				t.Fatalf("invalid keyboard lifecycle %+v err=%v", got, err)
			}
		})
	}
}

func TestWindowsKeyboardRejectsUnprovenReceipt(t *testing.T) {
	id := identity(fixtureSample(3, 1, nil).Header)
	const scan = windowsinput.BackendSendInputScanCode
	req := inputaction.DirectPressRequest{SchemaVersion: 1, Operation: "hold", Keys: []string{"Key_RightControl", "Key_W"}, HoldMS: 300, ExpectedForeground: id}
	result := inputaction.DirectPressResult{SchemaVersion: 1, Operation: "hold", Foreground: id, HoldMS: 300, Backend: scan, Keys: []inputaction.KeyReceipt{
		{Key: "Key_RightControl", Backend: scan, ScanCode: 29, Extended: true}, {Key: "Key_W", Backend: scan, ScanCode: 17}}}
	b, _ := json.Marshal(result)
	original := string(b)
	for _, pair := range [][2]string{
		{`"schemaVersion":1`, `"schemaVersion":2`}, {`"hold"`, `"chord"`}, {"Fixture.exe", "Other.exe"},
		{`"holdMs":300`, `"holdMs":200`}, {`"extended":true`, `"extended":false`}, {`,"extended":false`, ""},
		{`"scanCode":29`, `"scanCode":0`}, {`"scanCode":17`, `"scanCode":256`}, {scan, "sendinput-unicode"},
		{"Key_RightControl", "Key_LeftControl"}, {`"Key_W"`, `"Key_A"`}, {`"holdMs"`, `"screenX":0,"holdMs"`},
		{`"holdMs"`, `"text":"echo","holdMs"`}, {`"holdMs"`, `"characters":1,"holdMs"`},
		{`"holdMs"`, `"HOLDMS"`}, {`"holdMs"`, `"key":null,"holdMs"`},
	} {
		bad := strings.Replace(original, pair[0], pair[1], 1)
		if bad == original || decodeKeyboard([]byte(bad), req) != ErrReceipt {
			t.Errorf("accepted %v", pair)
		}
	}
	result.Keys[0], result.Keys[1] = result.Keys[1], result.Keys[0]
	b, _ = json.Marshal(result)
	if decodeKeyboard(b, req) != ErrReceipt {
		t.Error("accepted reordered keys")
	}
	req = inputaction.DirectPressRequest{SchemaVersion: 1, Operation: "text", Text: "🙂", ExpectedForeground: id}
	for _, out := range []inputaction.DirectPressResult{
		{SchemaVersion: 1, Operation: "text", Foreground: id, Characters: 2, Backend: "sendinput-unicode"},
		{SchemaVersion: 1, Operation: "text", Foreground: id, Characters: 1, Backend: scan},
	} {
		b, _ = json.Marshal(out)
		if decodeKeyboard(b, req) != ErrReceipt {
			t.Error("accepted wrong Unicode receipt")
		}
	}
}

func TestWindowsKeyCancellationDrainsAndNeverReplays(t *testing.T) {
	for _, mode := range []string{"cancel", "release-error", "malformed", "wrong-action", "wrong-runtime", "foreign-stop", "no-stop", "journal"} {
		t.Run(mode, func(t *testing.T) {
			var posts, stops, polls atomic.Int32
			w := testWindows(t, func(w http.ResponseWriter, r *http.Request) {
				v := keyInvocation()
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/key-inputs/invoke":
					posts.Add(1)
					switch mode {
					case "wrong-action":
						v.ActionID = pointerID
					case "wrong-runtime":
						v.Runtime = rules.WindowsPointerActionRuntimeV1
					case "foreign-stop":
						v.Stop.URL = "/other/stop"
					case "no-stop":
						v.Stop = nil
					}
					w.Header().Set("Location", testLocation)
					w.WriteHeader(202)
				case "POST " + testLocation + "/stop":
					stops.Add(1)
					v.State = invocation.StateCancelling
					w.WriteHeader(202)
				case "GET " + testLocation:
					polls.Add(1)
					v.State, v.Stop = invocation.StateCancelled, nil
					if mode == "release-error" {
						v.State, v.ErrorCode = invocation.StateFailed, "INPUT_RELEASE_FAILED"
					}
					if mode == "malformed" {
						v.State = invocation.StateCompleted
						v.Output = []byte(`{"text":"unexpected"}`)
					}
				default:
					t.Error("unexpected request", r.URL)
				}
				json.NewEncoder(w).Encode(v)
			})
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			s, m := fixtureSession(t, "ready", "HOLD 500 Key_W")
			s.scope = keysConfig().Scope
			turn, err := s.Next(ctx, allowBoundary)
			if err != nil {
				t.Fatal(err)
			}
			g := m.sample(turn.Frame.Sequence)
			var events []string
			w.record = func(event string, data any) error {
				b, _ := json.Marshal(data)
				if strings.Contains(string(b), "unexpected") {
					t.Error("malformed peer data copied to journal")
				}
				events = append(events, event)
				return nil
			}
			_, err = s.Send(ctx, turn.ID, g, func(ctx context.Context, c Call, accept func(Submission) error) (Receipt, error) {
				return w.Dispatch(ctx, g.Header, c, accept)
			}, func(a Submission) error {
				if mode == "journal" {
					return ErrJournal
				}
				if mode == "cancel" || mode == "release-error" {
					cancel()
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.Receive()
			if !errors.Is(err, ErrUncertain) || posts.Load() != 1 || m.barriers != 0 {
				t.Fatalf("unsafe completion %v, events %v", err, events)
			}
			if _, e := s.Next(ctx, allowBoundary); e != ErrClosed {
				t.Fatal("uncertain input retried")
			}
			switch mode {
			case "cancel", "release-error", "journal":
				if stops.Load() != 1 || polls.Load() != 1 || events[len(events)-1] != "input.stopped" {
					t.Fatalf("unclosed flight %v %v", err, events)
				}
				if mode == "release-error" && !errors.Is(err, ErrReceipt) {
					t.Fatal("release failure lost", err)
				}
			default:
				if stops.Load() != 0 {
					t.Fatal("stop sent to an unverified or terminal invocation")
				}
			}
		})
	}
}
