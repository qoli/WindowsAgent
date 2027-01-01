package windowsinput

import (
	"context"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/pointermotion"
)

func TestSpringDragReach(t *testing.T) {
	for _, tc := range []struct {
		dx, dy int
		want   uint32
	}{
		{0, 0, 206}, {80, 0, 246}, {-360, 480, 333}, {1919, 1079, 516},
	} {
		for _, scale := range []int{1, 2} {
			if got := pointermotion.SpringDragMS(tc.dx*scale, tc.dy*scale, 1920*scale, 1080*scale); got != tc.want {
				t.Errorf("%+v at scale %d: %d", tc, scale, got)
			}
		}
	}
}

func TestSpringDragPlayback(t *testing.T) {
	g, d := drag(), &fakePointer{}
	g.X, g.ToY, g.SpringDrag = 600, 800, true
	g.Duration = time.Duration(pointermotion.SpringDragMS(-600, 800, 1920, 1080)) * time.Millisecond
	if _, err := runGesture(context.Background(), d, 1920, 1080, g); err != nil {
		t.Fatal(err)
	}
	moves := d.moves
	if len(moves) != 1+int(g.Duration/(16*time.Millisecond)) || moves[0] != [2]int{600, 0} || moves[len(moves)-1] != [2]int{0, 800} || len(d.buttons) != 2 {
		t.Fatal(moves, d.buttons)
	}
	peak := 0
	for i := 1; i < len(moves); i++ {
		a, b := moves[i-1], moves[i]
		if b[0] > a[0] || b[1] < a[1] || absErr(4*b[0]+3*b[1]-2400) > 3 {
			t.Fatal(moves)
		}
		peak = max(peak, b[1]-a[1])
	}
	if peak <= moves[1][1] || peak <= 800-moves[len(moves)-2][1] {
		t.Fatal(moves)
	}
}
func absErr(n int) int { return max(n, -n) }
