package windowsinput

import "math"

// Critical damping (unit mass, k = ω², c = 2ω) reaches the drop without
// overshoot. This is ωt at the 2% settling boundary: (1+ωt) exp(-ωt) = .02.
const dragSettle = 5.83392170191739

// SpringDragMS blends Feel's precise and smooth frequencies geometrically.
// Use a fraction of the display diagonal for resolution independence. The
// square root gives a quarter-screen reach equal weight from both presets.
func SpringDragMS(dx, dy, width, height int) uint32 {
	const precise, smooth = 4.5, 1.8
	reach := math.Hypot(float64(dx), float64(dy)) / math.Hypot(float64(width), float64(height))
	hz := precise * math.Pow(smooth/precise, math.Sqrt(reach))
	return uint32(math.Round(1000 * dragSettle / (2 * math.Pi * hz)))
}

// Scale the spring's displacement to use the full available path by the
// settling boundary. This avoids a final jump over the residual 2%.
func springDragPoint(g PointerGesture, i, steps int) (int, int) {
	if i == steps {
		return g.ToX, g.ToY
	}
	u := dragSettle * float64(i) / float64(steps)
	f := (1 - (1+u)*math.Exp(-u)) / .98
	return g.X + int(math.Round(float64(g.ToX-g.X)*f)), g.Y + int(math.Round(float64(g.ToY-g.Y)*f))
}
