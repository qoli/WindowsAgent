package main

// 0 unknown, 1 near a visited location, 2 connected to the exterior.
// This field estimates exploration value only. It never changes the
// distances, walkability or wall tests in the route graph.
type footprint [side * side]uint8

func (s *Navigator) coverage() *footprint {
	const r = 14 // one step inside the typical visible blue exploration edge
	out := new(footprint)
	for _, p := range s.history {
		o := tile(p.Sub(s.p))
		if abs(o.X) > radius+r || abs(o.Y) > radius+r {
			continue
		}
		for y := max(-r, -radius-o.Y); y <= min(r, radius-o.Y); y++ {
			dy := y * y
			start := origin + o.X + (o.Y+y)*side
			for x := max(-r, -radius-o.X); x <= min(r, radius-o.X); x++ {
				if x*x+dy <= r*r {
					out[start+x] = 1
				}
			}
		}
	}
	var q [side * side]uint16
	tail := 0
	visit := func(i int) {
		if out[i] == 0 {
			out[i] = 2
			q[tail] = uint16(i)
			tail++
		}
	}
	for i := 0; i < side; i++ {
		visit(i)
		visit(side*(side-1) + i)
		visit(i * side)
		visit(i*side + side - 1)
	}
	for j := 0; j < tail; j++ {
		i := int(q[j])
		if i%side > 0 {
			visit(i - 1)
		}
		if i%side < side-1 {
			visit(i + 1)
		}
		if i >= side {
			visit(i - side)
		}
		if i < side*(side-1) {
			visit(i + side)
		}
	}
	return out
}
func (c *footprint) outer(v Pt) bool {
	p := tile(v)
	if abs(p.X) >= radius-5 || abs(p.Y) >= radius-5 {
		return true
	}
	center := origin + p.X + p.Y*side
	for y := -5; y <= 5; y++ {
		for x := -5; x <= 5; x++ {
			if c[center+x+y*side] == 2 {
				return true
			}
		}
	}
	return false
}
