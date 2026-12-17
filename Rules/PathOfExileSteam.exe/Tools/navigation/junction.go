package main

import "math"

// Collect candidates from all reachable blue frontiers, including ones
// which did not win the local route selection. Store a measured viewpoint,
// never a shortcut from the current position to an offscreen target.
type approach struct {
	target Pt
	cost   float64
	arc    int
}
type junction struct {
	id                        int
	target, first, view       Pt
	seen, last, viewTime, arc int
	baseline, approachCost    float64
	missing                   int
}
type exploration struct {
	items                  []junction
	id, idActive, activeAt int
	quiet                  int
}

func gatherChoice(fronts *[24]approach, v Pt, arc int, cost float64) {
	if arc < 38 || cost > 46 || v.Norm() > 146 {
		return
	}
	bin := (24 + round(v.angle()/15)) % 24
	old := fronts[bin]
	if old.arc == 0 || float64(min(85, arc))-.9*cost > float64(min(85, old.arc))-.9*old.cost {
		fronts[bin] = approach{v, cost, arc}
	}
}
func (s *Navigator) catalogue(t int, fronts [24]approach) {
	m := &s.todo
	for _, f := range fronts {
		if f.arc == 0 {
			continue
		}
		goal := s.p.Add(f.target)
		near, idx := 26., -1
		for j, b := range m.items {
			dist := b.target.Sub(goal).Norm()
			if dist < near && t-b.last <= 150 {
				near, idx = dist, j
			}
		}
		if idx < 0 {
			if len(m.items) >= 128 {
				continue
			}
			m.id++
			m.items = append(m.items, junction{id: m.id, target: goal, first: s.p, view: s.p, viewTime: t, last: t, arc: f.arc, seen: 1, approachCost: f.cost})
			continue
		}
		b := &m.items[idx]
		if b.last == t {
			continue
		}
		b.baseline = max(b.baseline, s.p.Sub(b.first).Norm())
		b.last, b.missing = t, 0
		b.arc = max(b.arc, f.arc)
		b.seen++
		b.target = b.target.Scale(.65).Add(goal.Scale(.35))
		if f.cost <= b.approachCost+3 || t-b.viewTime > 14 {
			b.viewTime, b.view, b.approachCost = t, s.p, f.cost
		}
	}
	kept := m.items[:0]
	for _, b := range m.items {
		v := b.target.Sub(s.p)
		if t-b.last > 500 || v.Norm() < 45 {
			continue
		}
		if b.last != t && math.Abs(v.X) < 145 && math.Abs(v.Y) < 103 {
			// Continue only when the blue frontier still exists in the newest preview.
			visible := false
			for y := -3; y <= 3 && !visible; y++ {
				for x := -3; x <= 3; x++ {
					center := tile(s.p)
					local := tile(v)
					c := s.cells[Tile{center.X + local.X + x, center.Y + local.Y + y}]
					if c.Time == t && c.Front >= 2 {
						visible = true
						break
					}
				}
			}
			if visible {
				b.missing = 0
			} else {
				b.missing++
			}
		}
		if b.missing >= 2 {
			continue
		}
		kept = append(kept, b)
	}
	m.items = kept
}
func (b junction) credible() bool {
	return b.seen >= 2 && b.baseline >= 14 && b.missing == 0 && b.arc >= 46
}
func (s *Navigator) unseen(t int, b junction) bool {
	if !b.credible() || t-b.last > 460 || t-b.viewTime >= 470 {
		return false
	}
	for _, q := range s.history {
		if q.Sub(b.target).Norm() < 48 {
			return false
		}
	}
	return true
}
func (s *Navigator) backToJunction(t int, g *field, d *Decision, c *footprint) bool {
	m := &s.todo
	if m.quiet < 2 || !d.R.good() || d.R.Peak < .13 || d.Relock != 0 {
		return false
	}
	best := infinity
	for _, b := range m.items {
		v := b.target.Sub(s.p)
		if math.Abs(v.X) < 151 && math.Abs(v.Y) < 108 || v.Norm() > 420 || !c.outer(v) || !s.unseen(t, b) {
			continue
		}
		// Prefer a recently seen, currently unvisited branch. Once a return
		// starts, keep it stable across comparable choices.
		price := .32*float64(t-b.last) + .65*b.approachCost
		if b.id == m.idActive && t-m.activeAt <= 3 {
			price -= 48
		}
		direct := b.view.Sub(s.p).Norm()
		if direct+price >= best || direct < 52 {
			continue
		}
		path, aim, length := s.returnTrail(g, &pin{hasView: true, viewpoint: b.view, viewTime: b.viewTime})
		if len(path) < 2 || aim.Norm() < 14 || length > max(2.5*direct, 140.) || length > direct+160 || length > 510 || length+price >= best {
			continue
		}
		best = length + price
		d.Junction = b.id
		d.Trail = true
		d.Target = b.target
		d.Path = path
		d.Aim = aim
		d.Arc = b.arc
		d.Cost = length / grid
	}
	if best >= infinity {
		return false
	}
	m.idActive, m.activeAt = d.Junction, t
	return true
}
