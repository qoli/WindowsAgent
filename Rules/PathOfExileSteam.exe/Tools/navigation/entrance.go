package main

import "math"

// An entrance partly hidden by a roof can have just one known side.
// Give a short bearing through the threshold only during a measured
// approach. Do not insert an invented remote endpoint into the world
// graph. Never route *to* the yellow mark as a destination.
func (s *Navigator) approaching(t int, g *field, d *Decision) bool {
	if len(s.trail) < 3 {
		return false
	}
	best := infinity
	h := tile(s.p)
	for j, a := range s.pins {
		if a.kind != "door" || a.crossed || a.last != t || !a.confirmed() || a.maxWidth < 10 {
			continue
		}
		v := a.pos.Sub(s.p)
		dist := v.Norm()
		if dist < 13 || dist > 70 {
			continue
		}
		// Do not suggest a passage just because it is in view. The player's
		// last few reliable positions must lead up to this entrance.
		var motion Pt
		for n := len(s.trail) - 1; n > 0 && n >= len(s.trail)-5; n-- {
			if !s.trail[n].linked {
				break
			}
			motion = s.p.Sub(s.trail[n-1].p)
			if motion.Norm() > 26 {
				break
			}
		}
		if motion.Norm() < 10 || v.Unit().Dot(motion.Unit()) < .57 {
			continue
		}
		// Keep the public "connected" decision separate from an incomplete
		// observation. Qualified through-routes already use the graph edges.
		complete := false
		for _, p := range g.passages {
			if p.id == j+1 {
				complete = true
				break
			}
		}
		if complete {
			continue
		}
		unexpected := false
		for _, q := range s.history {
			off := q.Sub(a.pos)
			if off.Norm() < 59 && off.Dot(v.Unit()) > 11 {
				unexpected = true
				break
			}
		}
		if unexpected {
			continue
		}
		// Look backwards from the symbol for aligned, supported floor.
		entry, quality := s.mouth(h, v, v.Unit().Scale(-1), t)
		if entry == 0 || quality < 6 || g.step[entry] == 0 || g.dist[entry] > 18 {
			continue
		}
		if at(entry).Norm() > 11 && !g.direct(at(entry)) {
			continue
		}
		if dist >= best {
			continue
		}
		best = dist
		d.Probe = true
		d.Through = j + 1
		d.Aim = v.Unit().Scale(min(41., dist+15))
		d.Target = a.pos.Add(v.Unit().Scale(15))
		d.Cost = g.dist[entry] + math.Abs(dist-at(entry).Norm())/grid
		d.Path = []Pt{v, at(entry)}
	}
	return best < infinity
}
