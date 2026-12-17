package main

import "math"

// The normal FFT estimates shifts modulo 256. After an open map, -158
// pixels can therefore look like +98, including a strong peak. Check the
// non-wrapping overlap in the real images before accepting that shift.
// When it fails, estimate at half scale using the entire minimap, keeping
// the same FFT size. No frames from the centre of the game are required.
func afterMap(old, now *Image, direct registration, elapsed int) (registration, bool) {
	if elapsed < 2 || elapsed > 55 || old == nil || now == nil {
		return registration{}, false
	}
	if direct.good() && direct.Ratio >= 3.5 && agrees(old, now, direct.Delta) {
		return direct, true
	}
	wide := correlate(halfSpectrum(old), halfSpectrum(now))
	wide.Delta = wide.Delta.Scale(2)
	if wide.Peak < .10 || wide.Ratio < 3 || wide.Delta.Norm() > float64(min(250, elapsed*68)) || !agrees(old, now, wide.Delta) {
		return registration{}, false
	}
	return wide, true
}

func (f *Image) mapInk(x, y int) int {
	if abs(x-cx) <= 10 && abs(y-cy) <= 10 {
		return 0
	}
	return f.contrastAt(y*width + x)
}

func halfSpectrum(f *Image) []complex128 {
	a := make([]complex128, n*n)
	for y := 6; y < height-6; y += 2 {
		for x := 6; x < width-6; x += 2 {
			h := f.mapInk(x, y) + f.mapInk(x+1, y) + f.mapInk(x, y+1) + f.mapInk(x+1, y+1)
			w := min(16, x-5, y-5, width-6-x, height-6-y)
			a[(y/2)*n+x/2] = complex(float64(w*h)/32, 0)
		}
	}
	fft2(a)
	return a
}

// Compare separate textured patches. A fixed HUD symbol, a tiny overlap,
// or two uniformly dark frames do not establish a common coordinate system.
func agrees(old, now *Image, delta Pt) bool {
	const patch = 24
	const size = patch * patch
	dx, dy := round(delta.X), round(delta.Y)
	x0, y0 := max(6, 6+dx), max(6, 6+dy)
	x1, y1 := min(width-6, width-6+dx), min(height-6, height-6+dy)
	total, matches, patches := 0., 0, 0
	for y := y0; y+patch <= y1; y += patch {
		for x := x0; x+patch <= x1; x += patch {
			var u, v, uu, vv, uv int64
			for j := y; j < y+patch; j++ {
				for i := x; i < x+patch; i++ {
					r, s := int64(old.mapInk(i, j)), int64(now.mapInk(i-dx, j-dy))
					u += r
					v += s
					uu += r * r
					vv += s * s
					uv += r * s
				}
			}
			uc, vc := uu*size-u*u, vv*size-v*v
			// Ignore low-contrast background noise in either view.
			// uc and vc are variances times size squared.
			if min(uc, vc) < size*size*64 {
				continue
			}
			r := float64(uv*size-u*v) / math.Sqrt(float64(uc)*float64(vc))
			total += r
			patches++
			if r > .28 {
				matches++
			}
		}
	}
	return matches >= 6 && 3*matches >= 2*patches && total >= .45*float64(patches)
}

// Reappearance in a similar-looking room can give a plausible local match
// and a contradictory historical match. Do not merge those two places.
func conflicts(direct registration, candidate Pt) bool {
	return direct.Ratio < 3.5 && direct.Delta.Norm() < 8 || candidate.Sub(direct.Delta).Norm() >= 3
}

// locate returns a pose or asks the caller to start a fresh segment. A
// full map may justify a wider search, but no recovery creates a trail link.
func (s *Navigator) locate(t int, f *Image, d *Decision) bool {
	elapsed := t - s.when
	full := s.lastMap == t-1 && s.mapStart == s.when+1
	if s.prev == nil || elapsed <= 0 || elapsed > 120 || (elapsed > 55 && !full) || len(s.cells) >= 320000 {
		return false
	}
	d.R = displacement(s.prev, f)
	matched := false
	switch {
	case elapsed > 55:
		// Only a two-keyframe match can restore a prolonged map view.
	case full:
		r, ok := afterMap(s.prev, f, d.R, elapsed)
		if ok {
			d.R, d.Relock, matched = r, s.when, true
		}
	case elapsed > 1:
		matched = d.R.good() && d.R.Ratio >= 3.5 && agrees(s.prev, f, d.R.Delta)
	default:
		matched = d.R.good() && (d.R.Delta.Norm() >= 8 || d.R.Ratio >= 2.5)
	}
	if matched {
		s.p = s.p.Add(d.R.Delta)
		return true
	}
	p, key, ok := s.relock(f, t)
	if !ok {
		return false
	}
	if elapsed <= 55 && d.R.Peak > .10 && conflicts(d.R, p.Sub(s.p)) && agrees(s.prev, f, d.R.Delta) {
		return false
	}
	s.p, d.Relock = p, key
	return true
}
