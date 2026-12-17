package main

type keyframe struct {
	t     int
	pos   Pt
	image *Image
}
type pin struct {
	previous, sample Pt
	pos              Pt
	last, seen       int
	reached          bool
	kind             string
	crossed          bool
	maxWidth         int
	first            Pt
	baseline         float64
}

func (s *Navigator) relock(f *Image, t int) (Pt, int, bool) {
	type candidate struct {
		pos       Pt
		when      int
		peak      float64
		viewpoint Pt
		ratio     float64
	}
	var cs []candidate
	// Long movements under the full map can exceed normal local bounds.
	// Extend only for an uninterrupted map, with strong evidence from
	// different viewpoints and a displacement inside the planning field.
	full := s.lastMap == t-1 && s.mapStart == s.when+1 && t-s.when >= 6 && t-s.when <= 120
	for j := len(s.anchors) - 1; j >= 0; j-- {
		a := s.anchors[j]
		if a.t == s.when || s.when-a.t > 48 {
			continue
		}
		r := displacement(a.image, f)
		if !r.good() || r.Peak < .12 || r.Ratio < 3 {
			continue
		}
		// Two old FFTs can agree on the same wrapped displacement. Require
		// evidence from real overlapping pixels before voting on the pose.
		if !agrees(a.image, f, r.Delta) {
			continue
		}
		p := a.pos.Add(r.Delta)
		distance := p.Sub(s.p).Norm()
		if distance > float64(min(290, (t-s.when)*95)) && (!full || distance > 390 || r.Peak < .20 || r.Ratio < 4) {
			continue
		}
		for _, prior := range cs {
			if max(distance, prior.pos.Sub(s.p).Norm()) > 290 {
				if !full || min(prior.peak, r.Peak) < .20 || min(prior.ratio, r.Ratio) < 4 || prior.viewpoint.Sub(a.pos).Norm() < 16 {
					continue
				}
			}
			if prior.pos.Sub(p).Norm() < 3 && max(prior.peak, r.Peak) > .18 {
				return prior.pos.Add(p).Scale(.5), prior.when, true
			}
		}
		cs = append(cs, candidate{p, a.t, r.Peak, a.pos, r.Ratio})
	}
	return Pt{}, 0, false
}

func (s *Navigator) cache(t int, f *Image) {
	s.anchors = append(s.anchors, keyframe{t, s.p, f})
	if len(s.anchors) > 12 {
		s.anchors[0] = keyframe{}
		s.anchors = s.anchors[1:]
	}
}

// A marker is an observation of a point of interest, never proof of a usable exit.
func (s *Navigator) markers(f *Image, t int) {
	var mask [width * height]byte
	var npcs []Pt
	stone := 0
	for k, c := range f.pixels {
		r, g, b := int(c.r), int(c.g), int(c.b)
		if g > 145 && abs(b-g) < 31 && abs(g-r) < 36 {
			stone++
		}
		if r > 176 && r > g+20 && g > 105 && g-b > 48 {
			mask[k] = 1
		}
		if r > 180 && g > 160 && abs(g-r) < 25 && g-b > 34 {
			mask[k] = 3
		}
	}
	for i := range mask {
		kind := mask[i]
		if kind == 0 {
			continue
		}
		todo := []int{i}
		mask[i] = 0
		x1, y1, x2, y2 := width, height, 0, 0
		for j := 0; j < len(todo); j++ {
			m := todo[j]
			x, y := m%width, m/width
			x1, y1, x2, y2 = min(x1, x), min(y1, y), max(x2, x), max(y2, y)
			for _, k := range [...]int{m - 1, m + 1, m - width, m + width} {
				if k >= 0 && k < len(mask) && abs(k%width-x) <= 1 && mask[k] == kind {
					mask[k] = 0
					todo = append(todo, k)
				}
			}
		}
		w, h := x2-x1+1, y2-y1+1
		if kind == 3 {
			if w >= 4 && w <= 10 && h >= 3 && h <= 7 && len(todo) >= 12 && len(todo) <= 42 {
				npcs = append(npcs, s.p.Add(Pt{float64(x1+x2)/2 - cx, float64(y1+y2)/2 - cy}))
			}
			continue
		}
		if kind == 1 {
			if w < 3 || w > 25 || h < 4 || h > 24 || len(todo) < 23 || len(todo) > 302 {
				continue
			}
			var red, contrast int
			for _, k := range todo {
				c := f.pixels[k]
				red += int(c.r) - int(c.g)
				contrast += int(c.g) - int(c.b)
			}
			// Orange transitions are irrelevant to area coverage. Keep the
			// bounded set of remembered symbols available for yellow doors.
			if red > len(todo)*80 || red < len(todo)*32 || contrast < len(todo)*65 || h < 7 && w < 12 || w*h < 36 {
				continue
			}
		}
		offset := Pt{float64(x1+x2)/2 - cx, float64(y1+y2)/2 - cy}
		const margin = 10
		if offset.Norm() < 11 || x1 < margin || x2 >= width-margin || y1 < margin || y2 >= height-margin {
			continue
		}
		pos := s.p.Add(offset)
		found := false
		for k := range s.pins {
			a := &s.pins[k]
			if a.kind == "door" && pos.Sub(a.pos).Norm() < 16 {
				a.baseline = max(a.baseline, s.p.Sub(a.first).Norm())
				a.maxWidth = max(a.maxWidth, w, h)
				// Weight a multi-part symbol once per timestamp.
				if a.last == t {
					a.sample = a.sample.Add(pos).Scale(.5)
				} else {
					a.previous = a.pos
					a.sample = pos
				}
				fraction := 1 / float64(min(8, a.seen+1))
				if a.seen == 1 && a.last == t {
					fraction = 1
				}
				a.pos = a.previous.Scale(1 - fraction).Add(a.sample.Scale(fraction))
				if a.last != t {
					a.seen++
				}
				a.last = t
				found = true
				break
			}
		}
		if !found && len(s.pins) < 96 {
			s.pins = append(s.pins, pin{previous: pos, sample: pos, first: s.p, maxWidth: max(w, h), pos: pos, last: t, seen: 1, kind: "door"})
		}
	}
	s.district(t, stone, npcs)
	for k := range s.pins {
		a := &s.pins[k]
		if a.kind == "door" && !a.crossed && a.seen >= 2 {
			a.crossed = crossing(a.pos, s.trail)
		}
		if a.reached {
			continue
		}
		limit := 22.
		if a.kind == "door" && a.maxWidth >= 11 {
			limit = 27
		}
		if a.crossed {
			a.reached = true
			continue
		}
		for _, q := range s.history {
			if a.pos.Sub(q).Norm() < limit {
				a.reached = true
				break
			}
		}
	}
}
