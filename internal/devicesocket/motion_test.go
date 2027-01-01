package devicesocket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/realtime"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

func TestMotionPlan(t *testing.T) {
	prev := &preflight{width: 1920, height: 1080, cursor: [2]int{360, 0}}
	for _, op := range []realtime.Operation{realtime.Move, realtime.Click, realtime.Right, realtime.Drag} {
		t.Run(string(op), func(t *testing.T) {
			c := realtime.Call{Op: op, Point: realtime.Point{Y: 480}}
			if op == realtime.Drag {
				c.To.X, c.DurationMS, c.SpringDrag = 600, 333, true
			}
			var q command
			if err := q.plan(c, prev); err != nil {
				t.Fatal(err)
			}
			path := q.Approach
			if len(path) < 3 || path[0] != (sample{0, 360, 0}) || path[1][0] != 8000 || path[len(path)-1] != (sample{228000, 0, 480}) {
				t.Fatalf("bad approach: %v", path)
			}
			for i, v := range path[1:] {
				last := path[i]
				if v[0] <= last[0] || v[1] > last[1] || v[2] < last[2] || (v[1] == last[1] && v[2] == last[2]) {
					t.Fatal(path)
				}
			}
			if op == realtime.Move {
				if q.PressDelayMS != 0 || q.ReleaseDelayMS != 0 || q.Drag != nil {
					t.Fatal(q)
				}
				return
			}
			if q.PressDelayMS != 40 {
				t.Fatal(q)
			}
			if op != realtime.Drag {
				if q.ReleaseDelayMS != 60 || q.Drag != nil {
					t.Fatal(q)
				}
				return
			}
			if q.ReleaseDelayMS != 16 || len(q.Drag) != 21 || q.Drag[0] != (sample{0, 0, 480}) || q.Drag[20] != (sample{333000, 600, 0}) || q.Drag[10][1] <= 300 {
				t.Fatal(q)
			}
		})
	}
}

func TestLinearDragAndStationaryApproach(t *testing.T) {
	c := realtime.Call{Op: realtime.Drag, Point: realtime.Point{X: 100, Y: 99}, DurationMS: 65}
	prev := &preflight{width: 1920, height: 1080, cursor: [2]int{100, 99}}
	var q command
	if err := q.plan(c, prev); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(q.Approach, []sample{{0, 100, 99}}) || !slices.Equal(q.Drag, []sample{{0, 100, 99}, {16250, 75, 75}, {32500, 50, 50}, {48750, 25, 25}, {65000, 0, 0}}) {
		t.Fatal(q)
	}
	c.DurationMS = 2000
	c.Point = realtime.Point{X: 1919, Y: 1079}
	var longest command
	if err := longest.plan(c, prev); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(longest)
	if err != nil || len(data)+1 > maxLine || len(longest.Drag) != 126 {
		t.Fatal(err, len(data))
	}
}

func TestPreflightCursor(t *testing.T) {
	var h evidencepull.Header
	h.RunID, h.ReaderID, h.Sequence, h.Source = "run", "reader", 1, &videocapture.Source{Epoch: 1}
	h.Width, h.Height = 100, 80
	for _, tc := range []struct {
		cursor, source string
		valid          bool
	}{
		{"[99,79]", "native", true}, {"[0,0]", "virtual", true}, {"[0,0]", "guess", false},
		{"[0]", "native", false}, {"[-1,0]", "native", false}, {"[100,0]", "native", false},
		{"[0,80]", "native", false}, {"[0,null]", "native", false}, {"[0,0,0]", "native", false},
	} {
		ch, peer := pipe(t)
		a := actions{channel: ch, run: "run", reader: "reader", ops: []realtime.Operation{realtime.Move}}
		go func() {
			defer peer.Close()
			var q command
			if json.NewDecoder(peer).Decode(&q) != nil || q.Type != "preflight" || q.Approach != nil {
				return
			}
			fmt.Fprintf(peer, `{"id":1,"state":"READY","cursor":%s,"cursorSource":%q}`+"\n", tc.cursor, tc.source)
		}()
		err := a.Preflight(context.Background(), h, realtime.Move)
		if (err == nil) != tc.valid || (a.pending != nil) != tc.valid {
			t.Fatalf("%v: %v", tc, err)
		}
		if !tc.valid {
			continue
		}
		c := realtime.Call{Protocol: realtime.ToolProtocol, ID: "call", Frame: a.pending.frame, Guard: a.pending.frame, Op: realtime.Move}
		_, err = a.Dispatch(context.Background(), h, c, func(realtime.Submission) error { return nil })
		if !errors.Is(err, realtime.ErrBinding) || a.pending != nil {
			t.Fatalf("reused frame: %v", err)
		}
	}
}
