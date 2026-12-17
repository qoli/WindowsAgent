package main

// A short fragment can be a real exploration edge on a narrow path.
// Count it only when the *current* image contains support at a location
// seen from different positions. Exclude bright travel icons and labels.
type edgeSample struct {
	t           int
	pose, point Pt
}

func (s *Navigator) gather(t int, f *Image) {
	out := s.fragments[:0]
	for _, r := range s.fragments {
		if t-r.t <= 4 {
			out = append(out, r)
		}
	}
	s.fragments = out
	h := tile(s.p)
	for y := -29; y <= 29; y++ {
		for x := -40; x <= 40; x++ {
			k := Tile{h.X + x, h.Y + y}
			if s.cells[k].Front < 2 {
				continue
			}
			mass := 0
			for b := -2; b <= 2; b++ {
				for a := -2; a <= 2; a++ {
					c := s.cells[Tile{k.X + a, k.Y + b}]
					if c.Time == t {
						mass += c.Front
					}
				}
			}
			if mass < 8 {
				continue
			}
			bright := 0
			for by := -12; by <= 12; by++ {
				for bx := -12; bx <= 12; bx++ {
					p := f.pixels[(cy+y*grid+by)*width+cx+x*grid+bx]
					if p.b > 210 && int(p.b)-int(p.r) > 36 && p.g > 125 {
						bright++
					}
				}
			}
			if bright > 3 {
				continue
			}
			if len(s.fragments) < 1000 {
				s.fragments = append(s.fragments, edgeSample{t, s.p, s.p.Add(Tile{x, y}.point())})
			}
		}
	}
}

func (s *Navigator) corroborated(t int, p Pt) bool {
	var live, other bool
	for j := len(s.fragments) - 1; j >= 0; j-- {
		r := s.fragments[j]
		if r.t == t {
			if !live && p.Sub(r.point).Norm() < 1 {
				live = true
			}
		} else {
			if !live {
				break
			}
			if t-r.t <= 4 && r.pose.Sub(s.p).Norm() >= 14 && p.Sub(r.point).Norm() <= 8 {
				other = true
				break
			}
		}
	}
	return live && other
}
