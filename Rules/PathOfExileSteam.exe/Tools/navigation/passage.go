package main

import "math"

// A passage is a short bidirectional connection through a local occlusion.
// Coordinates are relative to the current grid centre. Only the segment
// between two separately supported mouths may override white wall pixels.
type passage struct {
	id           int
	center, axis Pt
	a, b         int
}

func fieldIndex(v Pt) int {
	q := tile(v)
	return origin + q.X + q.Y*side
}

// Score narrow corridors on both sides. Require support beyond the icon,
// never treating unobserved black raster outside the map as known ground.
func (s *Navigator) mouth(h Tile, mid, v Pt, t int) (int, float64) {
	best, score := 0, -infinity
	normal := Pt{-v.Y, v.X}
	for length := 12.; length <= 28; length += 4 {
		n, near := 0, 0
		cost := 0.
		for j := 0; j < 4; j++ {
			for k := -1; k <= 1; k++ {
				p := mid.Add(v.Scale(length + 4*float64(j))).Add(normal.Scale(4 * float64(k)))
				q := tile(p)
				c, ok := s.cells[Tile{h.X + q.X, h.Y + q.Y}]
				if !ok || t-c.Time > 150 {
					continue
				}
				if c.Pass > 0 {
					cost += 1.8
					n++
					near++
					continue
				}
				if c.Wall >= 2 || c.Clutter >= 9 {
					cost -= 1.0
					continue
				}
				if c.Wall < 2 && c.Clutter <= 5 {
					n++
					cost += 1.
					if c.Near > 0 || c.Front >= 2 {
						near++
						cost += .45
					}
				}
			}
		}
		if n < 7 || near < 2 {
			continue
		}
		i := fieldIndex(mid.Add(v.Scale(length)))
		local := s.cells[Tile{h.X + i%side - radius, h.Y + i/side - radius}]
		if local.Time == 0 || local.Near == 0 || local.Front >= 2 || (local.Pass == 0 && (local.Wall >= 2 || local.Clutter >= 9)) {
			continue
		}
		cost -= .15 * length
		if cost > score {
			best, score = i, cost
		}
	}
	return best, score
}

func (s *Navigator) connect(g *field, t int, h Tile) {
	var parts *components
	for j, d := range s.pins {
		if d.kind != "door" || !d.confirmed() || t-d.last > 150 {
			continue
		}
		mid := d.pos.Sub(s.p)
		if math.Abs(mid.X) > grid*(radius-15) || math.Abs(mid.Y) > grid*(radius-15) {
			continue
		}
		if parts == nil {
			parts = g.regions()
		}
		wall := g.obstruction(mid)
		best, rank := -infinity, -1
		var chosen passage
		for n := 0; n < 16; n++ {
			theta := float64(n) * math.Pi / 16
			v := Pt{math.Cos(theta), math.Sin(theta)}
			a, x := s.mouth(h, mid, v, t)
			b, y := s.mouth(h, mid, v.Scale(-1), t)
			if a == 0 || b == 0 || g.step[a] == 0 || g.step[b] == 0 {
				continue
			}
			r := parts.connectivity(a, b)
			score := .6*(x+y) + .8*min(x, y) + 12*wall.normalSupport(v)
			if r > rank || r == rank && score > best {
				rank = r
				chosen = passage{j + 1, mid, v, a, b}
				best = score
			}
		}
		if chosen.id == 0 {
			continue
		}
		g.passages = append(g.passages, chosen)
	}
	for _, q := range g.passages {
		g.stitch(q)
	}
}

func (g *field) stitch(p passage) {
	if g.links == nil {
		g.links = make(map[int][]passage)
	}
	g.links[p.a] = append(g.links[p.a], p)
	g.links[p.b] = append(g.links[p.b], p)
}
func (p passage) other(i int) int {
	if i == p.a {
		return p.b
	}
	return p.a
}
func (g *field) connector(u, v int) (passage, bool) {
	for _, p := range g.links[u] {
		if p.other(u) == v {
			return p, true
		}
	}
	return passage{}, false
}
