package main

import "math"

// Arrival at a fork is measured on the first pass. After clearing a short
// spur, the incoming direction points out of that spur. Using it as the
// new main axis would keep sending the player past its opposite branch.
func (s *Navigator) arrival() Pt {
	for i, sample := range s.trail {
		if sample.p.Sub(s.p).Norm() > 22 {
			continue
		}
		for j := i - 1; j >= 0 && s.trail[j+1].linked; j-- {
			delta := sample.p.Sub(s.trail[j].p)
			if delta.Norm() >= 44 {
				return delta.Unit()
			}
		}
		break
	}
	return Pt{}
}

// This changes the order of reachable frontiers only. Cap the advantage
// over a straight corridor, leave a plateau for small changes of bearing,
// and allow the measured route cost and previous choice to break ties.
func sidePriority(heading, dir Pt) float64 {
	if heading == (Pt{}) {
		return 0
	}
	return 20 * min(1., max(0., (.78-math.Abs(heading.Dot(dir)))/.45))
}

// Low-weight preference for moving away from recent travel. Keep it
// independent of the different viewpoints used to confirm a branch.
func (s *Navigator) progressVector() Pt {
	var v Pt
	samples := min(24, len(s.history)-1)
	for j := 0; j < samples; j++ {
		delta := s.p.Sub(s.history[len(s.history)-2-j])
		v = v.Add(delta.Scale(1 / max(100., delta.Norm())))
	}
	return v.Scale(1 / float64(max(1, samples)))
}

// The broad explored footprint can contain two parallel passages. Keep a
// narrower footprint of actual positions for estimating repeated travel.
// Do not paint lines between samples across a gap or after relocalisation.
type walkedArea [side * side]bool

const (
	trailRadius = 5 // tiles, 20 minimap pixels
	lookAhead   = 74
)

func (s *Navigator) walkedBefore(t int) *walkedArea {
	a := new(walkedArea)
	for _, m := range s.trail {
		if t-m.t < 5 {
			break // ignore the immediate approach, including slow movement
		}
		p := tile(m.p.Sub(s.p))
		const extent = (lookAhead+grid-1)/grid + trailRadius
		if abs(p.X) > extent || abs(p.Y) > extent {
			continue
		}
		for j := -trailRadius; j <= trailRadius; j++ {
			for i := -trailRadius; i <= trailRadius; i++ {
				if i*i+j*j <= trailRadius*trailRadius {
					a[origin+p.X+i+(p.Y+j)*side] = true
				}
			}
		}
	}
	return a
}

// Count only the near leg of a route in grid units. Count the landing
// cell of a passage once, regardless of how much roof it crosses.
func (a *walkedArea) shared(g *field, i int) float64 {
	length := 0.
	for j := i; j != origin && j != 0; j = g.parent[j] {
		if !a[j] {
			continue
		}
		v := at(j)
		if r := v.Norm(); r < 20 || r > lookAhead {
			continue
		}
		length += min(math.Sqrt2, v.Sub(at(g.parent[j])).Norm()/grid)
	}
	return length
}

// With no observed returns a continuous sweep works well on open circuits.
// A recent U-turn is evidence that passing a spur may cost a return trip.
// Evaluate both arms over several samples so stopping to fight or making
// small adjustments does not trigger that preference. Never cross a gap.
func (s *Navigator) recentReversal() bool {
	trace := s.trail
	for k := len(trace) - 2; k >= max(1, len(trace)-90); k-- {
		if !trace[k+1].linked || !trace[k].linked {
			break
		}
		var before, after Pt
		for j := k + 1; j < min(len(trace), k+8) && trace[j].linked; j++ {
			after = trace[j].p.Sub(trace[k].p)
			if after.Norm() >= 36 {
				break
			}
		}
		for j := k - 1; j >= max(0, k-7) && trace[j+1].linked; j-- {
			before = trace[k].p.Sub(trace[j].p)
			if before.Norm() >= 36 {
				break
			}
		}
		if min(before.Norm(), after.Norm()) >= 26 && before.Unit().Dot(after.Unit()) < -.68 {
			return true
		}
	}
	return false
}
