// Package pointermotion defines the timing and coordinates shared by native
// pointer input and devices that play a precomputed path. It performs no I/O.
package pointermotion

import (
	"math"
	"time"
)

const (
	ApproachCadence = 8 * time.Millisecond
	PressDelay      = 40 * time.Millisecond
	DragDwell       = 16 * time.Millisecond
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

// SpringPoint scales the spring's displacement to use the full available path by the
// settling boundary. This avoids a final jump over the residual 2%.
func SpringPoint(x, y, toX, toY int, progress float64) (int, int) {
	if progress >= 1 {
		return toX, toY
	}
	u := springSettle * progress
	f := (1 - (1+u)*math.Exp(-u)) / .98
	return x + int(math.Round(float64(toX-x)*f)), y + int(math.Round(float64(toY-y)*f))
}

// ApproachDuration starts at Feel's instant frequency. Across the
// diagonal, blend precise and smooth equally so the eye can follow it.
func ApproachDuration(dx, dy, width, height int) time.Duration {
	if dx == 0 && dy == 0 {
		return 0
	}
	return time.Duration(springTravelMS(dx, dy, width, height, 6, math.Sqrt(4.5*1.8))) * time.Millisecond
}

// DragSteps returns the number of held moves for a validated drag.
func DragSteps(duration time.Duration) int {
	return int(duration / (16 * time.Millisecond))
}

// DragStep samples one held move, 1 through steps inclusive. Linear paths
// use integer division toward zero, including when dragging to the left.
func DragStep(x, y, toX, toY, i, steps int, spring bool) (int, int) {
	if spring {
		return SpringPoint(x, y, toX, toY, float64(i)/float64(steps))
	}
	return x + (toX-x)*i/steps, y + (toY-y)*i/steps
}
