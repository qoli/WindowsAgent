package windowsinput

import (
	"context"
	"errors"
	"math"
	"time"
)

// Critical damping (unit mass, k = ω², c = 2ω) reaches the drop without
// overshoot. This is ωt at the 2% settling boundary: (1+ωt) exp(-ωt) = .02.
const springSettle = 5.83392170191739

// SpringDragMS blends Feel's precise and smooth frequencies geometrically.
// Use a fraction of the display diagonal for resolution independence. The
// square root gives a quarter-screen reach equal weight from both presets.
func SpringDragMS(dx, dy, width, height int) uint32 {
	const precise, smooth = 4.5, 1.8
	return springTravelMS(dx, dy, width, height, precise, smooth)
}

func springTravelMS(dx, dy, width, height int, near, far float64) uint32 {
	reach := math.Hypot(float64(dx), float64(dy)) / math.Hypot(float64(width), float64(height))
	hz := near * math.Pow(far/near, math.Sqrt(reach))
	return uint32(math.Round(1000 * springSettle / (2 * math.Pi * hz)))
}

// Scale the spring's displacement to use the full available path by the
// settling boundary. This avoids a final jump over the residual 2%.
func springPoint(x, y, toX, toY int, progress float64) (int, int) {
	if progress >= 1 {
		return toX, toY
	}
	u := springSettle * progress
	f := (1 - (1+u)*math.Exp(-u)) / .98
	return x + int(math.Round(float64(toX-x)*f)), y + int(math.Round(float64(toY-y)*f))
}

// The unloaded pointer starts at Feel's instant frequency. Across the
// diagonal, blend precise and smooth equally so the eye can follow it.
func approachDuration(dx, dy, width, height int) time.Duration {
	if dx == 0 && dy == 0 {
		return 0
	}
	return time.Duration(springTravelMS(dx, dy, width, height, 6, math.Sqrt(4.5*1.8))) * time.Millisecond
}

// Sample the analytic spring on the input thread. Late wakeups skip missed
// samples, never replay a burst. Only the native starting position is used.
func approachPointer(ctx context.Context, dev pointerDevice, start PointerState, g PointerGesture, width, height int, check func() error, sample func() (PointerState, error)) error {
	travel := approachDuration(g.X-start.X, g.Y-start.Y, width, height)
	if travel == 0 {
		return nil
	}
	const cadence = 8 * time.Millisecond // 125 Hz pointer updates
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
		nx, ny := springPoint(start.X, start.Y, g.X, g.Y, float64(time.Since(began))/float64(travel))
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
