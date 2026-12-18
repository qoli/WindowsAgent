package main

// The waypoint on the 360x270 minimap is a pale horizontal ring around a
// triangle. Neither the upright blue checkpoint nor a cyan portal has this
// combination of two side arcs, a bright centre and three dark gaps.
const waypointFrames = 3

type waypoint struct {
	pos        Pt
	seen, last int
}

func waypointGlyph(f *Image) (Pt, bool) {
	var light [width * height]byte
	for i, px := range f.pixels {
		r, g, b := int(px.r), int(px.g), int(px.b)
		if b >= 208 && g >= 132 && r >= 96 && b >= r+23 && g >= r-12 && g <= r+70 {
			light[i] = 1
		}
	}
	best, next := 0, 0
	var at Pt
	for y := 8; y < height-8; y++ {
		for x := 10; x < width-10; x++ {
			i := y*width + x
			if light[i] == 0 || light[i-7]+light[i-6] == 0 || light[i+6]+light[i+7] == 0 {
				continue
			}
			count := func(l, r, top, bottom int) int {
				n := 0
				for j := top; j <= bottom; j++ {
					for _, v := range light[i+j*width+l : i+j*width+r+1] {
						n += int(v)
					}
				}
				return n
			}
			left, right := count(-8, -5, -3, 2), count(5, 8, -3, 2)
			top, bottom := count(-5, 5, -5, -3), count(-5, 5, 3, 5)
			center := count(-2, 2, -2, 1)
			if min(left, right) < 5 || top < 6 || bottom < 9 || center < 9 {
				continue
			}
			gaps := count(-5, -3, -2, 0) + count(3, 5, -2, 0) + count(-2, 2, 2, 3)
			score := 5*(min(10, left)+min(10, right)+min(14, bottom)+min(10, top)+min(13, center)) - 8*gaps
			if score < 195 {
				continue
			}
			pos := Pt{float64(x - cx), float64(y - cy)}
			if pos.Norm() < 10 {
				continue
			}
			// Nearby maxima describe one glyph. Distinct complete rings are ambiguous.
			if pos.Sub(at).Norm() > 5 {
				next = max(next, min(score, best))
			}
			if score > best {
				best, at = score, pos
			}
		}
	}
	return at, best > 0 && next == 0
}

func (a *atlas) markWaypoint(f *Image, player Pt, t int) {
	offset, ok := waypointGlyph(f)
	if !ok {
		return
	}
	p := player.Add(offset)
	for i := range a.waypoints {
		w := &a.waypoints[i]
		if w.pos.Sub(p).Norm() > 6 {
			continue
		}
		if w.seen < waypointFrames && w.last != t-1 {
			w.seen = 0
		}
		w.last = t
		w.seen++
		w.pos = w.pos.Add(p.Sub(w.pos).Scale(1 / float64(w.seen)))
		return
	}
	// Only confirmed landmarks survive a change of candidate.
	keep := a.waypoints[:0]
	for _, w := range a.waypoints {
		if w.seen >= waypointFrames {
			keep = append(keep, w)
		}
	}
	a.waypoints = keep
	if len(keep) < 8 {
		a.waypoints = append(keep, waypoint{p, 1, t})
	}
}

func (a *atlas) nearWaypoint(p Pt) bool {
	for _, w := range a.waypoints {
		if w.seen >= waypointFrames && w.pos.Sub(p).Norm() <= 12 {
			return true
		}
	}
	return false
}
