package main

// Map symbols for town NPCs should be spread around a district and travel
// with it. Sunlit roofs alone must not silence navigation for a long time.
type townView struct {
	time   int
	points []Pt
}

func distributed(points []Pt) bool {
	if len(points) < 4 {
		return false
	}
	minX, minY, maxX, maxY := points[0].X, points[0].Y, points[0].X, points[0].Y
	for _, p := range points[1:] {
		minX, maxX = min(minX, p.X), max(maxX, p.X)
		minY, maxY = min(minY, p.Y), max(maxY, p.Y)
	}
	return maxX-minX >= 72 && maxY-minY >= 36 && maxX-minX+maxY-minY >= 136
}

func (s *Navigator) district(t, stone int, points []Pt) {
	previous := s.districtView
	s.districtView = townView{}
	if stone < 13300 || !distributed(points) {
		return
	}
	s.districtView = townView{t, points}
	if t-previous.time != 1 || len(previous.points) < 4 {
		return
	}
	used := make([]bool, len(previous.points))
	matched := 0
	for _, p := range points {
		for j, q := range previous.points {
			if !used[j] && p.Sub(q).Norm() <= 6 {
				used[j] = true
				matched++
				break
			}
		}
	}
	if matched >= 3 {
		s.hub = t + 3
	}
}
