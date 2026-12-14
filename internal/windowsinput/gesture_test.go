package windowsinput

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

type fakePointer struct {
	state      PointerState
	samples    int
	moves      [][2]int
	buttons    [][2]bool
	notches    int
	onDown     func()
	failMove   int
	releaseErr error
	readErr    error
	clipped    bool
}

func (d *fakePointer) sample() (PointerState, error) {
	d.samples++
	return d.state, d.readErr
}
func (d *fakePointer) move(x, y int) error {
	d.moves = append(d.moves, [2]int{x, y})
	if d.failMove == len(d.moves) {
		return errors.New("move failed")
	}
	if !d.clipped {
		d.state.X, d.state.Y = x, y
	}
	return nil
}
func (d *fakePointer) button(right, down bool) error {
	d.buttons = append(d.buttons, [2]bool{right, down})
	if !down {
		return d.releaseErr
	}
	if d.onDown != nil {
		d.onDown()
	}
	return nil
}
func (d *fakePointer) scroll(n int) error { d.notches = n; return nil }

func drag() PointerGesture {
	return PointerGesture{Operation: PointerDragOperation, X: 80, Y: 0, ToX: 0, ToY: 60, Duration: 32 * time.Millisecond, CheckForeground: func() error { return nil }}
}

func TestDragPreflightAndRelease(t *testing.T) {
	for _, test := range []string{"complete", "cancel", "lost-focus", "lost-focus-and-release", "cancel-and-release", "failed-move", "outside", "busy", "clipped", "read-error"} {
		t.Run(test, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			g, d := drag(), &fakePointer{}
			focus := errors.New("foreground lost")
			switch test {
			case "cancel", "cancel-and-release":
				d.onDown = cancel
			case "lost-focus", "lost-focus-and-release":
				g.CheckForeground = func() error {
					if len(d.buttons) > 0 {
						return focus
					}
					return nil
				}
			case "failed-move":
				d.failMove = 2
			case "outside":
				g.ToX = 100
			case "busy":
				d.state.RightDown = true
			case "clipped":
				d.clipped = true
			case "read-error":
				d.readErr = errors.New("read denied")
			}
			if test == "cancel-and-release" || test == "lost-focus-and-release" {
				d.releaseErr = errors.New("release denied")
			}
			got, err := runGesture(ctx, d, 100, 100, g)
			if (err == nil) != (test == "complete") {
				t.Fatalf("result=%+v err=%v", got, err)
			}
			if test == "complete" && (!reflect.DeepEqual(d.moves, [][2]int{{80, 0}, {40, 30}, {0, 60}}) || got.Observed == nil || got.Observed.Y != 60) {
				t.Fatalf("result=%+v moves=%v", got, d.moves)
			}
			switch test {
			case "outside", "busy", "read-error":
				if len(d.moves) != 0 || len(d.buttons) != 0 {
					t.Fatalf("unexpected side effects: %+v", d)
				}
			case "clipped":
				if len(d.buttons) != 0 {
					t.Fatalf("down despite clipped cursor: %+v", d)
				}
			default:
				if !reflect.DeepEqual(d.buttons, [][2]bool{{false, true}, {false, false}}) {
					t.Fatalf("buttons=%v", d.buttons)
				}
			}
			var release *ReleaseError
			if errors.As(err, &release) != (d.releaseErr != nil) {
				t.Fatalf("release lost: %v", err)
			}
			if d.onDown != nil && (!errors.Is(err, context.Canceled) || len(d.moves) != 1) {
				t.Fatalf("cancellation err=%v moves=%v", err, d.moves)
			}
			if (test == "lost-focus" || test == "lost-focus-and-release") && (!errors.Is(err, focus) || len(d.moves) != 1) {
				t.Fatalf("focus err=%v moves=%v", err, d.moves)
			}
		})
	}
}

func TestMoveKeepsPreflightSampleWithoutResampling(t *testing.T) {
	for _, clipped := range []bool{false, true} {
		start := PointerState{X: 5, Y: 9, SampledAt: time.Unix(1234, 5678).UTC()}
		dev := &fakePointer{state: start, clipped: clipped}
		evidence, err := runGesture(context.Background(), dev, 200, 100, PointerGesture{
			Operation: PointerMoveOperation, X: 103, Y: 94, CheckForeground: func() error { return nil },
		})
		if err != nil || dev.samples != 2 || len(dev.moves) != 1 || len(dev.buttons) != 0 {
			t.Fatalf("gesture effects %+v err=%v", dev, err)
		}
		if evidence.BeforeMove == nil || *evidence.BeforeMove != start || evidence.Observed == nil || *evidence.Observed != dev.state || evidence.BeforeMove == evidence.Observed {
			t.Fatalf("before=%+v observed=%+v", evidence.BeforeMove, evidence.Observed)
		}
		if evidence.ScreenX != 103 || evidence.ScreenY != 94 || clipped != (*evidence.Observed == start) {
			t.Fatal("commanded position replaced measured state")
		}
	}
}

func TestScrollGuardAfterMoveBeforeInjection(t *testing.T) {
	for _, mode := range []string{"ok", "clipped", "rejected", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			d := &fakePointer{clipped: mode == "clipped"}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			checks := 0
			g := PointerGesture{Operation: PointerScrollOperation, Notches: -2, X: 27, Y: 36,
				CheckForeground: func() error { return nil },
				BeforeScroll: func() error {
					checks++
					if d.state.X != 27 || d.state.Y != 36 || d.notches != 0 {
						t.Fatalf("wrong wheel injection order: %+v", d)
					}
					if mode == "rejected" {
						return errors.New("modifier")
					}
					if mode == "cancelled" {
						cancel()
					}
					return nil
				}}
			_, err := runGesture(ctx, d, 100, 100, g)
			if (err == nil) != (mode == "ok") || len(d.buttons) != 0 || len(d.moves) != 1 {
				t.Fatalf("unexpected gesture %+v error=%v", d, err)
			}
			if mode == "clipped" && checks != 0 || mode != "clipped" && checks != 1 ||
				mode == "ok" && d.notches != -2 || mode != "ok" && d.notches != 0 {
				t.Fatalf("guards=%d notches=%d", checks, d.notches)
			}
		})
	}
}

func TestStateMoveScrollAndRightClick(t *testing.T) {
	for _, op := range []string{PointerStateOperation, PointerMoveOperation, PointerScrollOperation, PointerRightClickOperation} {
		t.Run(op, func(t *testing.T) {
			d := &fakePointer{state: PointerState{X: 15, Y: 20}}
			g := PointerGesture{Operation: op, CheckForeground: func() error { return nil }}
			if op == PointerStateOperation {
				d.state.LeftDown = true
			} else {
				g.X, g.Y = 97, 32
			}
			if op == PointerRightClickOperation {
				g.Duration = time.Millisecond
			}
			if op == PointerScrollOperation {
				g.Notches = -3
			}
			if op == PointerMoveOperation {
				d.clipped = true
			}
			got, err := runGesture(context.Background(), d, 100, 100, g)
			if err != nil || got.Observed == nil || *got.Observed != d.state {
				t.Fatalf("got=%+v err=%v", got, err)
			}
			if op == PointerStateOperation && (len(d.moves) != 0 || !got.Observed.LeftDown || got.ScreenX != 15) {
				t.Fatalf("state=%+v, moves=%v", got, d.moves)
			}
			if op != PointerMoveOperation && got.BeforeMove != nil {
				t.Fatal("unexpected pre-movement evidence for", op)
			}
			if op == PointerMoveOperation && (got.ScreenX != 97 || got.Observed.X != 15) {
				t.Fatalf("requested vs observed: %+v", got)
			}
			if op == PointerRightClickOperation {
				if !reflect.DeepEqual(d.buttons, [][2]bool{{true, true}, {true, false}}) {
					t.Fatalf("buttons=%v", d.buttons)
				}
			} else if len(d.buttons) != 0 {
				t.Fatalf("unexpected button input %v", d.buttons)
			}
			if d.notches != g.Notches {
				t.Fatalf("notches=%d", d.notches)
			}
		})
	}
}
