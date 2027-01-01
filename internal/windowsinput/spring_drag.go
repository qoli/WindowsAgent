package windowsinput

import (
	"context"
	"errors"
	"time"

	"github.com/qoli/WindowsAgent/internal/pointermotion"
)

// Sample the analytic spring on the input thread. Late wakeups skip missed
// samples, never replay a burst. Only the native starting position is used.
func approachPointer(ctx context.Context, dev pointerDevice, start PointerState, g PointerGesture, width, height int, check func() error, sample func() (PointerState, error)) error {
	travel := pointermotion.ApproachDuration(g.X-start.X, g.Y-start.Y, width, height)
	if travel == 0 {
		return nil
	}
	const cadence = pointermotion.ApproachCadence
	began := time.Now()
	x, y := start.X, start.Y
	for x != g.X || y != g.Y {
		elapsed := time.Since(began)
		next := min((elapsed/cadence+1)*cadence, travel)
		if err := waitPointer(ctx, next-elapsed); err != nil {
			return err
		}
		if err := check(); err != nil {
			return err
		}
		p, err := sample()
		if err != nil {
			return err
		}
		if err = requireButtonsUp(p); err != nil {
			return err
		}
		if p.X != x || p.Y != y {
			return &Error{Code: "INPUT_POINTER_MOVED", Stage: "checking-pointer-position", Cause: errors.New("cursor moved during approach")}
		}
		nx, ny := pointermotion.SpringPoint(start.X, start.Y, g.X, g.Y, float64(time.Since(began))/float64(travel))
		if nx == x && ny == y {
			continue
		}
		if err = dev.move(nx, ny); err != nil {
			return err
		}
		x, y = nx, ny
	}
	return nil
}
