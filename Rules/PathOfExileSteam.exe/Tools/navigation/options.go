package main

import "math"

// Compare distinct *outgoing paths*, rather than counting how many
// 4-pixel samples happen to lie on the same exploration boundary.
type option struct {
	dir    Pt
	score  float64
	active bool
}
type options [16]option

func firstStep(g *field, idx int) Pt {
	p := idx
	for g.parent[p] != origin && g.parent[p] != 0 && at(g.parent[p]).Norm() >= 30 {
		p = g.parent[p]
	}
	return at(p).Unit()
}
func (o *options) push(g *field, idx int, score float64) {
	dir := firstStep(g, idx)
	bin := (16 + round(dir.angle()/22.5)) % 16
	if !o[bin].active || o[bin].score < score {
		o[bin] = option{dir, score, true}
	}
}
func (o *options) ambiguity(g *field, idx int) (int, float64) {
	if idx == 0 {
		return 0, 0
	}
	dir := firstStep(g, idx)
	best := o[(16+round(dir.angle()/22.5))%16]
	if !best.active {
		return 0, 0
	}
	margin, count := 24., 0
	for _, r := range o {
		if !r.active {
			continue
		}
		gap := best.score - r.score
		if gap <= 10 {
			count++
		}
		if best.dir.Dot(r.dir) < math.Cos(math.Pi/4) {
			margin = min(margin, gap)
		}
	}
	return count, margin
}

// On open ground a broad ring of visible frontiers can offer several
// reasonable bearings. Check comparable approach costs in separate sectors
// so an arbitrary point on that arc does not look like a certain turn.
type spread [16]struct {
	n       int
	closest float64
}

func (s *spread) add(g *field, i int) {
	v := at(i)
	k := (16 + round(v.angle()/22.5)) % 16
	r := &s[k]
	if r.n == 0 || g.dist[i] < r.closest {
		r.closest = g.dist[i]
	}
	r.n++
}
func (s spread) wide(g *field, idx int) bool {
	if idx == 0 {
		return false
	}
	v := at(idx).Unit()
	n := 0
	for k, r := range s {
		if r.n < 3 || r.closest > 1.5*g.dist[idx] {
			continue
		}
		theta := float64(k) * math.Pi / 8
		if v.Dot(Pt{math.Cos(theta), math.Sin(theta)}) < .5 {
			n += r.n
		}
	}
	return n >= 6
}
