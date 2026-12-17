package main

// Confidence is an ordinal evidence label. It is not an estimated
// probability of finding an exit, and cannot create a route.
const (
	hidden = "hidden"
	hollow = "hollow"
	solid  = "solid"
)

func (s *Navigator) confidence(t int, d Decision) (string, string) {
	switch {
	case !d.Show() || d.Aim.Norm() < 10:
		return hidden, "NO_DIRECTION"
	case d.Enclosed:
		return hollow, "INNER_FRONTIER"
	case d.Junction > 0:
		return hollow, "UNVISITED_JUNCTION"
	case d.Tentative:
		return hollow, "OCCLUSION"
	case d.Probe:
		return hollow, "ONE_SIDE"
	case d.ShortEdge:
		return hollow, "SHORT_EDGE"
	case d.Relock != 0 || !d.R.good() || d.R.Peak < .14 || d.R.Ratio < 2.4:
		return hollow, "REGISTRATION"
	case t-s.chosen != 1:
		return hollow, "FIRST_SAMPLE"
	case d.Aim.Unit().Dot(s.dir) < .82:
		return hollow, "TURN"
	case d.Goal == "" && !d.Trail && (d.Lead < 6 || d.NearBest >= 5):
		return hollow, "ALTERNATIVES"
	case d.Aim.Norm() < 17:
		return hollow, "TIGHT_CORNER"
	}
	if d.Through > 0 {
		for _, q := range d.Doors {
			if q.ID == d.Through && q.Connected && q.OnMap && q.Frames >= 3 {
				return solid, "LINKED_MOUTHS"
			}
		}
		return hollow, "PASSAGE"
	}
	if d.Trail {
		if len(d.Path) >= 2 && d.ReturnVia != 0 && d.Arc >= 38 {
			return solid, "MEASURED_ROUTE"
		}
		return hollow, "REMEMBERED_ROUTE"
	}
	if d.Goal != "" {
		p := s.lookup(d.Marker)
		if p != nil && p.seen >= 3 && p.last == t && d.Cost <= 44 {
			return solid, "MARKER"
		}
		return hollow, "MARKER"
	}
	if !d.Local || d.Cost > 50 {
		return hollow, "DISTANT_EDGE"
	}
	if d.Arc < 38 {
		return hollow, "LIMITED_EDGE"
	}
	if d.Wide {
		return hollow, "WIDE_EDGE"
	}
	// Pure exploration lacks a fixed waypoint. If the surroundings have
	// shifted against this suggestion, wait for a steadier observation.
	if len(s.trail) >= 3 {
		last := len(s.trail) - 1
		if s.trail[last].linked && s.trail[last-1].linked {
			a := s.p.Sub(s.trail[last-1].p)
			b := s.trail[last-1].p.Sub(s.trail[last-2].p)
			if min(a.Norm(), b.Norm()) >= 14 && a.Unit().Dot(b.Unit()) < -.25 {
				return hollow, "REVERSAL"
			}
			delta := s.p.Sub(s.trail[last-2].p)
			if delta.Norm() > 25 && delta.Dot(d.Aim) < 0 {
				return hollow, "OPPOSING_MOTION"
			}
		}
	}
	return solid, "LOCAL_EDGE"
}
