package main

// DoorObservation contains map coordinates, not screen coordinates. Across
// means that the measured track crossed the symbol; it does not assert an
// interaction, unlocked state or quest progress.
type DoorObservation struct {
	Connected           bool
	A, B                Pt
	ID                  int
	Pos                 Pt
	Frames              int
	OnMap, Near, Across bool
}

func (a *pin) confirmed() bool {
	return a.seen >= 2 && (a.kind != "door" || a.baseline >= 6 || a.seen >= 4)
}

func (s *Navigator) doors(t int) []DoorObservation {
	var out []DoorObservation
	for j, a := range s.pins {
		if a.kind != "door" || !a.confirmed() || t-a.last > 150 {
			continue
		}
		out = append(out, DoorObservation{ID: j + 1, Pos: a.pos, Frames: a.seen, OnMap: a.last == t, Near: a.reached, Across: a.crossed})
	}
	return out
}

// Require a measured approach from different sides. A pause on the icon
// or disappearance of the HUD alone gives no crossing evidence.
func crossing(door Pt, trace []stepSample) bool {
	if len(trace) < 2 {
		return false
	}
	for j := len(trace) - 1; j > 0 && j >= len(trace)-6; j-- {
		v := trace[j].p.Sub(door)
		if v.Norm() < 16 || v.Norm() > 61 {
			continue
		}
		for k := j - 1; k >= 0 && k >= j-4; k-- {
			if !trace[k+1].linked {
				break
			}
			u := trace[k].p.Sub(door)
			if u.Norm() < 16 || u.Norm() > 61 || v.Unit().Dot(u.Unit()) > -.40 {
				continue
			}
			if mathAbsCross(u, v)/u.Sub(v).Norm() <= 16 {
				return true
			}
		}
	}
	return false
}
func mathAbsCross(a, b Pt) float64 {
	d := a.X*b.Y - a.Y*b.X
	return max(d, -d)
}
