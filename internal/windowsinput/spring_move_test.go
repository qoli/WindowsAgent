package windowsinput

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/pointermotion"
)

func TestSpringMoveReach(t *testing.T) {
	for _, tc := range []struct {
		dx, dy int
		ms     int64
	}{
		{0, 0, 0}, {80, 0, 178}, {-360, 480, 228}, {1919, 1079, 326},
	} {
		for _, scale := range []int{1, 2} {
			got := pointermotion.ApproachDuration(tc.dx*scale, tc.dy*scale, 1920*scale, 1080*scale)
			if got.Milliseconds() != tc.ms || got.Milliseconds() >= int64(pointermotion.SpringDragMS(tc.dx, tc.dy, 1920, 1080)) {
				t.Fatal(tc, scale, got)
			}
		}
	}
}

func TestSpringMoveBeforeInput(t *testing.T) {
	for _, op := range []string{PointerMoveOperation, PointerLeftClickOperation, PointerRightClickOperation, PointerDragOperation, PointerModifiedClickOperation} {
		t.Run(op, func(t *testing.T) {
			d := &clickDevice{}
			d.state.X = 600
			g := PointerGesture{Operation: op, SpringMove: true, Y: 800, CheckForeground: func() error { return nil }}
			var downAt int
			d.onDown = func() { downAt = len(d.moves) }
			var err error
			switch op {
			case PointerLeftClickOperation, PointerRightClickOperation:
				g.Duration = 60 * time.Millisecond
			case PointerDragOperation:
				g.ToX, g.ToY, g.Duration, g.SpringDrag = 400, 300, 64*time.Millisecond, true
			case PointerModifiedClickOperation:
				g.Chord = &ClickChord{Button: "LEFT", Keys: []string{"Key_LeftShift"}}
				g.Duration = 60 * time.Millisecond
				_, err = runModifiedClick(context.Background(), d, 1920, 1080, g)
			}
			if op != PointerModifiedClickOperation {
				_, err = runGesture(context.Background(), &d.fakePointer, 1920, 1080, g)
			}
			if err != nil {
				t.Fatal(err)
			}
			end := len(d.moves)
			switch op {
			case PointerMoveOperation:
				if len(d.buttons) != 0 {
					t.Fatal(d.buttons)
				}
			case PointerModifiedClickOperation:
				if len(d.events) != 4 || d.events[1] != "+LEFT" {
					t.Fatal(d.events)
				}
			default:
				if op == PointerDragOperation {
					end -= 4
					if d.state.X != 400 || d.state.Y != 300 {
						t.Fatal(d.state)
					}
				}
				right := op == PointerRightClickOperation
				if downAt != end || len(d.buttons) != 2 || d.buttons[0] != [2]bool{right, true} || d.buttons[1] != [2]bool{right, false} {
					t.Fatal(d.buttons, downAt, end)
				}
			}
			if end < 2 || d.moves[end-1] != [2]int{0, 800} {
				t.Fatal(d.moves)
			}
			prev := [2]int{600, 0}
			for _, p := range d.moves[:end] {
				if p == prev || p[0] > prev[0] || p[1] < prev[1] || absErr(4*p[0]+3*p[1]-2400) > 3 {
					t.Fatal(d.moves)
				}
				prev = p
			}
		})
	}
}

func TestSpringMoveInterruption(t *testing.T) {
	for _, mode := range []string{"cancel", "focus", "drift", "button", "stationary"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d := &fakePointer{}
			g := PointerGesture{Operation: PointerLeftClickOperation, SpringMove: true, X: 900, Duration: 60 * time.Millisecond}
			if mode == "stationary" {
				d.state.X = g.X
			}
			g.CheckForeground = func() error {
				if len(d.moves) > 0 {
					switch mode {
					case "cancel":
						cancel()
					case "focus":
						return errors.New("lost focus")
					case "drift":
						d.state.Y++
					case "button":
						d.state.RightDown = true
					}
				}
				return nil
			}
			_, err := runGesture(ctx, d, 1920, 1080, g)
			if mode == "stationary" {
				if err != nil || len(d.moves) != 0 || len(d.buttons) != 2 {
					t.Fatal(err, d)
				}
			} else if err == nil || len(d.buttons) != 0 || len(d.moves) != 1 {
				t.Fatal(err, d)
			}
		})
	}
}
