package main

// Remember a verified exploration edge, not the door. A route can contain
// a passage in either direction; the frontier remains the destination.
type branch struct {
	target, viewpoint      Pt
	first, last, seen, via int
}

func (s *Navigator) remember(t int, d *Decision) {
	if !d.Show() || !d.Local || d.Arc < 32 || d.Goal != "" {
		return
	}
	id := 0
	if len(d.Via) > 0 {
		id = d.Via[0]
	}
	for i := range s.branches {
		b := &s.branches[i]
		if t-b.last > 80 || b.target.Sub(d.Target).Norm() > 25 {
			continue
		}
		if id != 0 {
			b.via = id
		}
		b.target = d.Target
		b.viewpoint = s.p
		b.last = t
		b.seen++
		return
	}
	if len(s.branches) >= 64 {
		s.branches = s.branches[1:]
	}
	s.branches = append(s.branches, branch{d.Target, s.p, t, t, 1, id})
}

// A successful relock recovers a position, never a stale arrow. Recheck
// the remembered frontier and the links from the *current* pose before
// planning back to a vantage point. A vanished or visited edge retires.
func (s *Navigator) revisit(t int, g *field, d *Decision) bool {
	best := infinity
	for i := range s.branches {
		b := &s.branches[i]
		if t-b.last > 130 || b.seen < 2 || b.via == 0 {
			continue
		}
		if b.via > len(s.pins) || !s.pins[b.via-1].confirmed() {
			continue
		}
		if s.pins[b.via-1].kind != "door" || s.pins[b.via-1].crossed {
			continue
		}
		v := b.target.Sub(s.p)
		if (abs(round(v.X)) < 150 && abs(round(v.Y)) < 114) || v.Norm() > 370 {
			continue
		}
		near := infinity
		for _, p := range s.history {
			near = min(near, p.Sub(b.target).Norm())
		}
		if near < 45 {
			continue
		}
		q := tile(v)
		support := 0
		for y := -3; y <= 3; y++ {
			for x := -3; x <= 3; x++ {
				k := origin + q.X + x + (q.Y+y)*side
				c := g.data[k]
				if c.Front >= 2 && t-c.Time <= 140 {
					support = max(support, g.arc(k))
				}
			}
		}
		if support < 27 {
			continue
		}
		path, aim, length := s.returnTrail(g, &pin{hasView: true, viewpoint: b.viewpoint, viewTime: b.last})
		if len(path) < 2 || aim.Norm() < 12 || length > max(2.5*v.Norm(), 190.) {
			continue
		}
		// Select short evidenced routes over shortcuts through unknown ground.
		cost := length + .45*float64(t-b.last)
		if cost >= best {
			continue
		}
		best = cost
		d.Trail = true
		d.Arc = support
		d.Cost = length / grid
		d.Target = b.target
		d.Path = path
		d.Aim = aim
		d.ReturnVia = b.via
	}
	return best < infinity
}
