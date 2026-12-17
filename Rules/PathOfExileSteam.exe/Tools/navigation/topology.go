package main

import "math"

// Label the support already on the map before inserting any door links.
// A yellow symbol is never itself a destination or a new patch of floor.
// This flood uses the same anti-corner-cutting rule as the weighted planner.
type components struct {
	label   [side * side]uint16
	patches []regionInfo
}
type regionInfo struct {
	area, front int
	travelled   bool
}

func (g *field) regions() *components {
	m := new(components)
	m.patches = append(m.patches, regionInfo{})
	queue := make([]int, 0, side*side)
	for i, w := range g.step {
		if w == 0 || g.data[i].Front >= 2 || m.label[i] != 0 {
			continue
		}
		id := uint16(len(m.patches))
		queue = append(queue[:0], i)
		m.label[i] = id
		r := regionInfo{}
		for head := 0; head < len(queue); head++ {
			j := queue[head]
			r.area++
			if g.data[j].Pass > 0 || j == origin {
				r.travelled = true
			}
			for k, v := range moves {
				z := j + v
				if z < 0 || z >= side*side || abs(z%side-j%side) > 1 || g.step[z] == 0 || m.label[z] != 0 {
					continue
				}
				if k >= 4 {
					dx := z%side - j%side
					if g.step[j+dx] == 0 || g.step[z-dx] == 0 {
						continue
					}
				}
				if g.data[z].Front >= 2 {
					r.front++
					continue
				}
				m.label[z] = id
				queue = append(queue, z)
			}
		}
		m.patches = append(m.patches, r)
	}
	return m
}

// Prefer passage axes which connect known corridors. A side that only
// touches isolated pixels behind a roof is weaker than a branch that
// already borders an observed exploration edge.
func (m *components) connectivity(a, b int) int {
	x, y := m.label[a], m.label[b]
	if x == 0 || y == 0 || x == y {
		return 0
	}
	u, v := m.patches[x], m.patches[y]
	if u.area < 3 || v.area < 3 {
		return 0
	}
	if u.travelled && v.front >= 3 || v.travelled && u.front >= 3 {
		return 3
	}
	if u.travelled && v.travelled {
		return 2
	}
	return 1
}

// Estimate the local wall tangent from the second moment of the obstructed
// cells around the symbol. A round or sparse blob has no preferred axis.
// This is only a tie-breaker between pairs of supported mouths.
type barrier struct {
	xx, xy, yy float64
	n          int
}

func (g *field) obstruction(mid Pt) barrier {
	var w barrier
	k := fieldIndex(mid)
	for y := -6; y <= 6; y++ {
		for x := -6; x <= 6; x++ {
			i := k + x + y*side
			d := at(i).Sub(mid)
			r := d.Norm()
			if r < 8 || r > 24 || g.data[i].Time == 0 || g.step[i] != 0 || g.data[i].Front >= 2 {
				continue
			}
			v := d.Unit()
			w.xx += v.X * v.X
			w.xy += v.X * v.Y
			w.yy += v.Y * v.Y
			w.n++
		}
	}
	return w
}
func (w barrier) normalSupport(v Pt) float64 {
	if w.n < 4 {
		return 0
	}
	along := v.X*v.X*w.xx + v.Y*v.Y*w.yy + 2*v.X*v.Y*w.xy
	return 1 - 2*along/float64(w.n)
}

// Count overlap with measured travel on the near part of a proposed path.
// Ignore the player's footprint and distant legs. A necessary return stays
// possible, but has a higher cost than taking an unexplored adjacent corridor.
func (g *field) overlap(i int) float64 {
	length := 0.
	for j := i; j != origin && j != 0; j = g.parent[j] {
		v := at(j)
		if r := v.Norm(); r < 16 || r > 64 || g.data[j].Pass == 0 {
			continue
		}
		length += math.Min(1.414, v.Sub(at(g.parent[j])).Norm()/grid)
	}
	return length
}
