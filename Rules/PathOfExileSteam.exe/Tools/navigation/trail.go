package main

import "math"

type stepSample struct {
	t      int
	p      Pt
	linked bool
}

func (s *Navigator) addStep(t int, d Decision) bool {
	r := d.R
	last := len(s.trail) - 1
	ok := d.Relock == 0 && last >= 0 && s.trail[last].t == t-1 && r.good() && r.Peak >= .11 && r.Ratio >= 2 && r.Delta.Norm() <= 67
	s.trail = append(s.trail, stepSample{t, s.p, ok})
	for len(s.trail) > 0 && s.trail[0].t < t-510 {
		s.trail = s.trail[1:]
	}
	return ok
}

// Cross-links are only allowed where the two positions overlap and the
// intervening strip is supported by the raster. Never assume a door is open.
func (g *field) bridge(a, b, originPoint Pt) bool {
	delta := b.Sub(a)
	n := max(1, int(math.Ceil(delta.Norm()/1.8)))
	for j := 0; j <= n; j++ {
		q := tile(a.Add(delta.Scale(float64(j) / float64(n))).Sub(originPoint))
		if abs(q.X) >= radius || abs(q.Y) >= radius {
			return false
		}
		k := origin + q.X + q.Y*side
		if g.step[k] == 0 || g.data[k].Front >= 2 || g.step[k] >= 3.5 {
			return false
		}
	}
	return true
}

// Route to an actual viewpoint from which a frontier was seen.
// The path stops at that viewpoint. The last few metres are recomputed from
// the present map once they come back into view.
func (s *Navigator) returnTrail(g *field, viewpoint Pt, viewTime int) ([]Pt, Pt, float64) {
	end := len(s.trail) - 1
	if end < 2 || s.p.Sub(viewpoint).Norm() < 48 {
		return nil, Pt{}, 0
	}
	head := s.p
	dist := make([]float64, end+1)
	link := make([]int, end+1)
	done := make([]bool, end+1)
	for i := range dist {
		dist[i] = infinity
		link[i] = -1
	}
	dist[end] = 0
	first := -1
	for {
		j := -1
		for k := range dist {
			if !done[k] && dist[k] < infinity && (j < 0 || dist[k] < dist[j]) {
				j = k
			}
		}
		if j < 0 || dist[j] > 740 {
			break
		}
		done[j] = true
		pos := s.trail[j].p
		if s.trail[j].t == viewTime {
			first = j
			break
		}
		for k, q := range s.trail {
			if done[k] || q.p.Sub(s.p).Norm() > 405 {
				continue
			}
			gap := q.p.Sub(pos).Norm()
			temporal := abs(j-k) == 1 && s.trail[max(j, k)].linked
			if !temporal && (gap > 26 || !g.bridge(pos, q.p, head)) {
				continue
			}
			cost := dist[j] + gap + .6
			if !temporal {
				cost += 2
			}
			if cost < dist[k] {
				dist[k] = cost
				link[k] = j
			}
		}
	}
	if first < 0 {
		return nil, Pt{}, 0
	}
	path := make([]Pt, 0, end)
	for j := first; j != end; j = link[j] {
		path = append(path, s.trail[j].p.Sub(s.p))
	}
	// A loop closure often links to the previous sample a few pixels
	// behind the player. Skip such a link only when the next measured
	// segment is itself visible and clear. Never shortcut a wall.
	for len(path) > 1 {
		a, b := path[len(path)-1], path[len(path)-2]
		if a.Norm() > 27 || b.Norm() > 60 || !g.direct(b) {
			break
		}
		path = path[:len(path)-1]
	}
	var aim Pt
	for j := len(path) - 1; j >= 0; j-- {
		v := path[j]
		if v.Norm() < 8 {
			continue
		}
		if aim.Norm() > 14 && aim.Unit().Dot(v.Unit()) < .84 {
			break
		}
		candidate := v.Unit().Scale(min(41., v.Norm()))
		if !g.direct(candidate) {
			if aim.Norm() >= 14 {
				break
			}
			// Accept only a measured segment connected to the current point.
			if v.Norm() > 67 || j != len(path)-1 || !s.trail[end].linked || s.trail[end-1].p.Sub(s.p).Sub(v).Norm() > 1 {
				break
			}
		}
		aim = candidate
		if aim.Norm() >= 37 {
			break
		}
	}
	return path, aim, dist[first]
}
