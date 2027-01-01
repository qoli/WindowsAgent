package windowsinput

import (
	"context"
	"errors"
	"testing"
	"time"
)

type traceDevice struct {
	fakePointer
	failDiagnostic bool
}

func (d *traceDevice) button(right, down bool) error {
	err := d.fakePointer.button(right, down)
	if err == nil {
		d.state.LeftDown = down
	}
	return err
}
func (d *traceDevice) sample() (PointerState, error) {
	if d.failDiagnostic && d.state.LeftDown {
		return PointerState{}, errors.New("no diagnostic sample")
	}
	d.state.SampledAt = time.Now().UTC()
	return d.fakePointer.sample()
}

func TestNativeDragTimeline(t *testing.T) {
	for _, mode := range []string{"normal", "sample-error", "cancel", "release-error", "move-error"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			dev := &traceDevice{}
			g := drag()
			g.DragTrace = &DragTrace{}
			switch mode {
			case "cancel":
				dev.onDown = cancel
			case "move-error":
				dev.failMove = 2
			case "release-error":
				dev.releaseErr = errors.New("release")
			case "sample-error":
				dev.failDiagnostic = true
			}
			_, err := runGesture(ctx, dev, 100, 100, g)
			if (err == nil) != (mode == "normal" || mode == "sample-error") {
				t.Fatal(err)
			}
			steps := g.DragTrace.Steps
			if g.DragTrace.StartedAt.IsZero() || len(dev.buttons) != 2 {
				t.Fatal(steps)
			}
			var prev int64
			var moves, ups int
			for i, s := range steps {
				if s.StartUS < prev || s.EndUS < s.StartUS {
					t.Fatal(s)
				}
				prev = s.EndUS
				switch s.Event {
				case "move":
					if *s.Target != (DragTarget{dev.moves[moves][0], dev.moves[moves][1]}) || steps[i+1].Event != "afterMove" || s.OK == (mode == "move-error" && moves == 1) {
						t.Fatal(s)
					}
					moves++
				case "leftUp":
					ups++
					before, after := steps[i-1], steps[i+1]
					if before.Event != "beforeRelease" || after.Event != "afterRelease" || s.OK == (mode == "release-error") || after.Observed.LeftDown != !s.OK {
						t.Fatal(steps)
					}
					if mode == "sample-error" {
						if before.OK || before.Observed != nil {
							t.Fatal(before)
						}
					} else if !before.Observed.LeftDown {
						t.Fatal(before)
					}
					if mode == "normal" && (moves != 3 || s.StartUS-steps[i-3].EndUS < 15999 || before.Observed.X != g.ToX) {
						t.Fatal(steps)
					}
				}
			}
			if ups != 1 || moves != len(dev.moves) {
				t.Fatal(steps)
			}
		})
	}
}

// At the normal Realtime duration, account for the source positioning move
// separately from the 17 interpolated moves made with the button down.
func TestRealtimeDragSamplesEveryPoint(t *testing.T) {
	g := drag()
	g.Duration = 275 * time.Millisecond
	g.DragTrace = &DragTrace{}
	dev := &traceDevice{}
	if _, err := runGesture(context.Background(), dev, 100, 100, g); err != nil {
		t.Fatal(err)
	}
	n := 0
	for i, s := range g.DragTrace.Steps {
		if s.Event != "move" {
			continue
		}
		next := g.DragTrace.Steps[i+1]
		obs := next.Observed
		if next.Event != "afterMove" || obs == nil || obs.X != s.Target.X || obs.Y != s.Target.Y || obs.LeftDown != (n > 0) {
			t.Fatalf("point %d: %+v %+v", n, s, obs)
		}
		n++
	}
	if n != 18 {
		t.Fatalf("got %d move attempts", n)
	}
}
