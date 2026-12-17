package main

// A sliver over a bright roof may be the visible part of an entrance.
// It is too small to become a landmark or a traversable link. Keep only
// consecutive observations and allow a tentative approach on known ground.
type sliver struct {
	world Pt
	pose  Pt
	time  int
}

func (s *Navigator) occlusions(f *Image, t int) {
	old := s.slivers
	s.slivers = nil
	s.hints = nil
	var mask [width * height]bool
	for i, p := range f.pixels {
		r, g, b := int(p.r), int(p.g), int(p.b)
		mask[i] = r >= 130 && g >= 95 && r-g >= 25 && r-g < 85 && g-b >= 35
	}
	for i := range mask {
		if !mask[i] {
			continue
		}
		sumX, sumY := 0, 0
		x1, x2, y1, y2 := width, 0, height, 0
		q := []int{i}
		mask[i] = false
		for j := 0; j < len(q); j++ {
			k := q[j]
			x, y := k%width, k/width
			sumX += x
			sumY += y
			x1, x2, y1, y2 = min(x1, x), max(x2, x), min(y1, y), max(y2, y)
			for _, u := range [...]int{k - 1, k + 1, k - width, k + width} {
				if u >= 0 && u < len(mask) && abs(u%width-x) < 2 && mask[u] {
					q = append(q, u)
					mask[u] = false
				}
			}
		}
		w, h := x2-x1+1, y2-y1+1
		if len(q) < 6 || len(q) >= 25 || min(w, h) < 2 || max(w, h) < 4 || w > 9 || h > 10 || x1 < 15 || x2 >= width-15 || y1 < 15 || y2 >= height-15 {
			continue
		}
		p := Pt{float64(sumX)/float64(len(q)) - cx, float64(sumY)/float64(len(q)) - cy}
		if p.Norm() < 25 || p.Norm() > 150 {
			continue
		}
		rock := 0
		for y := cy + round(p.Y) - 14; y <= cy+round(p.Y)+14; y++ {
			for x := cx + round(p.X) - 14; x <= cx+round(p.X)+14; x++ {
				c := f.pixels[y*width+x]
				lo, hi := min(c.r, c.g, c.b), max(c.r, c.g, c.b)
				if lo >= 105 && hi-lo < 48 {
					rock++
				}
			}
		}
		if rock*5 < 29*29*3 {
			continue
		}
		spot := s.p.Add(p)
		s.slivers = append(s.slivers, sliver{spot, s.p, t})
		for _, a := range old {
			if a.time == t-1 && a.pose.Sub(s.p).Norm() >= 14 && a.world.Sub(spot).Norm() <= 4 {
				s.hints = append(s.hints, spot)
				break
			}
		}
	}
}

func (s *Navigator) approachOcclusion(t int, g *field, d *Decision) bool {
	if !d.R.good() || d.R.Peak < .14 || d.R.Ratio < 2.4 || d.Relock != 0 || len(s.hints) == 0 {
		return false
	}
	for _, a := range s.hints[1:] {
		if a.Sub(s.hints[0]).Norm() > 16 {
			return false
		}
	}
	spot := s.hints[0]
	v := spot.Sub(s.p)
	for _, p := range s.history {
		if p.Sub(spot).Norm() < 34 {
			return false
		}
	}
	for _, a := range s.pins {
		if a.confirmed() && a.pos.Sub(spot).Norm() < 26 {
			return false
		}
	}
	best, idx := infinity, 0
	q := tile(v)
	for y := -12; y <= 12; y++ {
		for x := -12; x <= 12; x++ {
			i := origin + q.X + x + (q.Y+y)*side
			c := g.data[i]
			if c.Time != t || c.Near == 0 || c.Front >= 2 || c.Wall >= 2 || c.Clutter >= 9 || g.step[i] == 0 || g.dist[i] > 52 {
				continue
			}
			p := at(i)
			gap := p.Sub(v)
			if gap.Norm() > 46 || gap.Norm() < 14 || gap.Dot(v.Unit()) > -10 || p.Norm() < 18 || p.Dot(v.Unit()) < .54*v.Norm() || mathAbsCross(p, v.Unit()) > 20 {
				continue
			}
			price := g.dist[i]*.45 + gap.Norm() + mathAbsCross(p, v.Unit())*.6
			if price < best {
				best = price
				idx = i
			}
		}
	}
	if idx == 0 {
		return false
	}
	var aim Pt
	var path []Pt
	for i := idx; i != origin; i = g.parent[i] {
		p := at(i)
		if _, ok := g.connector(i, g.parent[i]); ok {
			return false
		}
		path = append(path, p)
		if aim == (Pt{}) && p.Norm() <= 43 && g.direct(p) {
			aim = p
		}
	}
	if aim.Norm() < 14 || aim.Unit().Dot(v.Unit()) < .60 {
		return false
	}
	d.Tentative = true
	d.Marker = spot
	d.Aim = aim
	d.Cost = g.dist[idx]
	d.Path = path
	d.Target = at(idx).Add(s.p)
	return true
}
