package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/invocation"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

func TestWindowsModifiedClick(t *testing.T) {
	h := fixtureSample(9, 1, make(chan struct{})).Header
	c := Call{Protocol: ToolProtocol, ID: "m", Guard: reference(h), Op: ModClick, Point: Point{0, 220},
		ModifiedInput: ModifiedInput{Button: "RIGHT", Modifiers: "CTRL+SHIFT", ModifierKeys: "Key_RightControl Key_LeftShift"}}
	chord := c.chord()
	req := pointeraction.DirectClickRequest{SchemaVersion: 1, ExpectedForeground: identity(h), Operation: "modified-click", X: &c.Point.X, Y: &c.Point.Y, HoldMS: 60, Chord: &chord}
	const scan = windowsinput.BackendSendInputScanCode
	out := pointeraction.DirectClickResult{SchemaVersion: 1, Foreground: identity(h), Operation: "modified-click", Button: "RIGHT", Backend: "sendinput-pointer",
		CoordinateSpace: "native-primary-screen", ScreenWidth: h.Width, ScreenHeight: h.Height, ScreenY: 220, HoldMS: 60,
		Observed: &windowsinput.PointerState{Y: 220, SampledAt: time.Now()},
		Modified: &windowsinput.ModifierEvidence{Modifiers: "CTRL+SHIFT", Released: true, Keys: []windowsinput.KeyReceipt{
			{Key: "Key_RightControl", Backend: scan, ScanCode: 29, Extended: true}, {Key: "Key_LeftShift", Backend: scan, ScanCode: 42},
		}}}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"success", "cancel", "no-stop", "noninterruptible", "wrong-terminal", "missing-modifiers", "missing-pointer", "wrong-button", "key-stuck", "cursor", "hybrid"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			var posts, stops atomic.Int32
			w := testWindows(t, func(w http.ResponseWriter, r *http.Request) {
				v := exampleInvocation()
				v.Execution = keyInvocation().Execution
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/pointer-inputs/invoke":
					posts.Add(1)
					var q pointeraction.DirectClickRequest
					d := json.NewDecoder(r.Body)
					d.DisallowUnknownFields()
					if d.Decode(&q) != nil || q.Validate() != nil || !reflect.DeepEqual(q, req) {
						t.Errorf("wrong request %+v", q)
					}
					if mode == "no-stop" {
						v.Stop = nil
					}
					if mode == "noninterruptible" {
						v.Execution.Interruptible = false
					}
					w.Header().Set("Location", testLocation)
					w.WriteHeader(202)
				case "POST " + testLocation + "/stop":
					stops.Add(1)
					v.State, v.Stop = invocation.StateCancelled, nil
					w.WriteHeader(202)
				case "GET " + testLocation:
					v.State, v.Stop = invocation.StateCompleted, nil
					var got pointeraction.DirectClickResult
					if err := json.Unmarshal(raw, &got); err != nil {
						t.Error(err)
					}
					switch mode {
					case "wrong-terminal":
						v.Execution.Interruptible = false
					case "missing-modifiers":
						got.Modified = nil
					case "missing-pointer":
						got.Observed = nil
					case "wrong-button":
						got.Button = "LEFT"
					case "key-stuck":
						got.Modified.Released = false
					case "cursor":
						got.Observed.RightDown = true
					}
					v.Output, _ = json.Marshal(got)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				json.NewEncoder(w).Encode(v)
			})
			if mode == "hybrid" {
				for _, mutate := range []func(*Call){
					func(b *Call) { b.Op = Right }, func(b *Call) { b.Op = Press }, func(b *Call) { b.Keys = "Key_W" },
					func(b *Call) { b.ModifierKeys = "Key_LeftShift" }, func(b *Call) { b.Button = "MIDDLE" },
					func(b *Call) { b.ModifierKeys = "Key_A Key_LeftShift" },
				} {
					bad := c
					mutate(&bad)
					if _, err := w.Dispatch(ctx, h, bad, recorded); err != ErrReceipt {
						t.Errorf("accepted malformed call %+v", bad)
					}
				}
				if posts.Load() != 0 {
					t.Fatal("posted a malformed command")
				}
				return
			}
			n := 0
			got, err := w.Dispatch(ctx, h, c, func(s Submission) error {
				n++
				if s.Call != c || s.Invocation != "act_fixture" {
					t.Error("wrong submission")
				}
				if mode == "cancel" {
					cancel()
				}
				return nil
			})
			if n != 1 || posts.Load() != 1 || (stops.Load() != 0) != (mode == "cancel" || mode == "noninterruptible") || stops.Load() > 1 {
				t.Fatalf("accepts=%d posts=%d stops=%d error=%v", n, posts.Load(), stops.Load(), err)
			}
			if mode == "success" {
				if err != nil || got.Call != c || got.State != "COMPLETED" || w.cursor == nil || *w.cursor != c.Point {
					t.Fatalf("bad lifecycle %+v %v", got, err)
				}
				return
			}
			want := ErrReceipt
			switch mode {
			case "no-stop", "noninterruptible":
				want = ErrStatus
			case "cancel":
				want = context.Canceled
			case "cursor":
				want = ErrCursor
			}
			if !errors.Is(err, want) || w.cursor != nil {
				t.Fatalf("bad receipt %v (%v)", got, err)
			}
		})
	}
	for _, pair := range [][2]string{
		{"CTRL+SHIFT", "SHIFT+CTRL"}, {"Key_LeftShift", "Key_RightShift"}, {scan, "sendinput-unicode"},
		{`"scanCode":29`, `"scanCode":0`}, {`"extended":true`, `"extended":false`}, {`,"extended":false`, ""},
		{`"released":true`, `"RELEASED":true`}, {`"modified":`, `"chord":null,"modified":`},
	} {
		bad := strings.Replace(string(raw), pair[0], pair[1], 1)
		if _, err := decodePointer([]byte(bad), h, req); bad == string(raw) || err != ErrReceipt {
			t.Errorf("accepted %v", pair)
		}
	}
}
