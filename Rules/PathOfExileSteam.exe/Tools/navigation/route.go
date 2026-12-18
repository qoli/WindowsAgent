package main

import (
	"container/heap"
	"math"
)

const (
	grid   = 4
	radius = 105
	side   = radius*2 + 1
	origin = radius * (side + 1)
)

type Tile struct{ X, Y int }

func tile(p Pt) Tile     { return Tile{round(p.X / grid), round(p.Y / grid)} }
func (q Tile) point() Pt { return Pt{float64(q.X * grid), float64(q.Y * grid)} }
func at(i int) Pt        { return Pt{float64((i%side - radius) * grid), float64((i/side - radius) * grid)} }

type cell struct {
	Time                 int
	Front, Wall, Clutter int
	Pass, Near           int
}
type Decision struct {
	Linked                  bool
	Shared                  float64 `json:",omitempty"`
	Enclosed                bool    `json:",omitempty"`
	Junction                int     `json:",omitempty"`
	Available               int     `json:",omitempty"`
	Tentative               bool    `json:",omitempty"`
	Wide                    bool    `json:",omitempty"`
	NearBest                int
	Lead                    float64
	Shape, Basis            string
	ShortEdge               bool `json:",omitempty"`
	Probe                   bool `json:",omitempty"`
	Local                   bool
	ReturnVia               int               `json:",omitempty"`
	Via                     []int             `json:",omitempty"`
	Through                 int               `json:",omitempty"`
	Doors                   []DoorObservation `json:",omitempty"`
	Relock                  int
	Trail                   bool
	Goal                    string
	Marker                  Pt
	T, Mark, Label, Segment int
	Mode                    string
	P, Target, Aim          Pt
	Angle                   float64
	R                       registration
	Arc, Options            int
	Cost                    float64
	Path                    []Pt `json:",omitempty"`
}
type Navigator struct {
	todo              exploration
	districtView      townView
	slivers           []sliver
	hints             []Pt
	fragments         []edgeSample
	branches          []branch
	lastMap, mapStart int
	trail             []stepSample
	hub               int
	anchors           []keyframe
	pins              []pin
	cells             map[Tile]cell
	prev              *Image
	segment, when     int
	p                 Pt
	history           []Pt
	target, dir       Pt
	chosen            int
}

func (s *Navigator) reset() {
	s.segment++
	s.todo = exploration{}
	s.lastMap = 0
	s.mapStart = 0
	s.anchors = nil
	s.fragments = nil
	s.branches = nil
	s.slivers = nil
	s.hints = nil
	s.trail = nil
	s.districtView = townView{}
	s.hub = -1
	s.pins = nil
	s.cells = make(map[Tile]cell)
	s.p = Pt{}
	s.history = nil
	s.target = Pt{}
	s.dir = Pt{}
	s.chosen = -100
	s.prev = nil
}

func (s *Navigator) step(t int, f *Image) Decision {
	d := Decision{T: t, Mark: f.Mark, Label: f.Label, Segment: s.segment, Mode: "HIDE", Shape: hidden, Basis: "NO_DIRECTION"}
	if !f.visible() {
		s.todo.quiet = 0
		if f.AreaText {
			d.Mode = "MAP"
			if s.lastMap != t-1 || s.mapStart == 0 {
				s.mapStart = t
			}
			s.lastMap = t
		}
		return d
	}
	if !s.locate(t, f, &d) {
		s.reset()
	}
	s.lastMap = 0
	s.mapStart = 0
	d.P = s.p
	d.Segment = s.segment
	s.prev = f
	s.when = t
	s.cache(t, f)
	s.observe(t, f)
	d.Linked = s.addStep(t, d)
	if d.Linked {
		s.trace(t, d.R.Delta)
	}
	s.history = append(s.history, s.p)
	if len(s.history) > 600 {
		s.history = s.history[1:]
	}
	s.markers(f, t)
	d.Doors = s.doors(t)
	if s.hub >= t {
		s.todo.quiet = 0
		d.Mode = "HUB"
		s.chosen = -100
		return d
	}
	s.gather(t, f)
	s.occlusions(f, t)
	if len(s.history) < 2 {
		d.Mode = "LOCK"
		return d
	}
	if len(s.history) > 4 {
		recent := s.history[len(s.history)-5:]
		spread := 0.
		for _, p := range recent {
			spread = max(spread, p.Sub(s.p).Norm())
		}
		if spread < 8 {
			d.Mode = "STILL"
			return d
		}
	}
	s.route(t, &d)
	s.remember(t, &d)
	return d
}

// V9 wall/frontier colour and contrast tests, before cell voting.
func lineContrast(f *Image, i int) int {
	return f.luma[i] - min(f.luma[i-5], f.luma[i+5], f.luma[i-5*width], f.luma[i+5*width])
}
func mapLine(c rgb, d int) byte {
	r, g, b := int(c.r), int(c.g), int(c.b)
	if g < 67 || b >= 206 || b-r < 11 {
		return 0
	}
	if b-r >= 45 && g-r >= 23 && b-g >= 5 && g >= 74 && d > 20 {
		return 2
	}
	if b-g >= 13 && abs(g-r) < 17 && b < 205 && d > 24 {
		return 1
	}
	return 0
}

func (s *Navigator) observe(t int, f *Image) {
	// Classify on a pixel grid aligned to the continuously tracked map.
	h := tile(s.p)
	// Sample on the same player-relative lattice at every frame. The
	// world grid is retained for history and off-screen observations.
	for y := -31; y <= 31; y++ {
		for x := -42; x <= 42; x++ {
			tx, ty := x*grid, y*grid
			sq := tx*tx + ty*ty
			k := Tile{h.X + x, h.Y + y}
			prev := s.cells[k]
			var edge, line, tex, bright int
			for j := ty + cy - 2; j < ty+cy+2; j++ {
				for i := j*width + tx + cx - 2; i < j*width+tx+cx+2; i++ {
					l := f.luma[i]
					d := lineContrast(f, i)
					switch mapLine(f.pixels[i], d) {
					case 2:
						edge++
					case 1:
						line++
					}
					if l > 115 && d > 28 {
						tex++
					}
					if l >= 140 {
						bright++
					}
				}
			}
			if sq < 100 {
				tex = 0
				line = 0
				bright = 0
			}
			if sq < 53*53 {
				edge = 0
			}
			// Keep old frontier cells for routing only while off-screen. A visible
			// blue line that has vanished is evidence the exploration edge changed.
			c := cell{Time: t, Front: edge, Wall: line, Clutter: max(tex, bright), Pass: prev.Pass, Near: prev.Near}
			if sq <= 80*80 {
				c.Near = t + 1
			}
			if prev.Time > 0 && t-prev.Time <= 12 {
				if prev.Wall >= 4 && line == 0 && edge == 0 {
					c.Wall = 1
				}
				if prev.Clutter >= 9 && c.Clutter < 4 {
					c.Clutter = 4
				}
			}
			if sq < 12*12 {
				c.Pass = t + 1
			}
			s.cells[k] = c
		}
	}
}

// Bridge only short consecutive steps. Long jumps or re-localisations do
// not establish a walkable corridor through unknown cells.
func (s *Navigator) trace(t int, delta Pt) {
	steps := int(math.Ceil(delta.Norm() / 4))
	for j := 1; j < steps; j++ {
		h := tile(s.p.Sub(delta.Scale(float64(j) / float64(steps))))
		for y := -1; y <= 1; y++ {
			for x := -1; x <= 1; x++ {
				key := Tile{h.X + x, h.Y + y}
				c, ok := s.cells[key]
				if ok && c.Time == t && c.Wall < 2 && c.Clutter < 10 {
					c.Pass = t + 1
					s.cells[key] = c
				}
			}
		}
	}
}

type node struct {
	cost float64
	idx  int
}
type queue []node

func (q queue) Len() int { return len(q) }
func (q queue) Less(i, j int) bool {
	if q[i].cost == q[j].cost {
		return q[i].idx < q[j].idx
	}
	return q[i].cost < q[j].cost
}
func (q queue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *queue) Push(x any)   { *q = append(*q, x.(node)) }
func (q *queue) Pop() any     { p := *q; x := p[len(p)-1]; *q = p[:len(p)-1]; return x }

var moves = [8]int{1, -1, side, -side, side + 1, side - 1, -side + 1, -side - 1}

const infinity = 1e6

type field struct {
	links      map[int][]passage
	passages   []passage
	data       [side * side]cell
	dist, step [side * side]float64
	parent     [side * side]int
}

func (s *Navigator) plan(t int) *field {
	g := new(field)
	h := tile(s.p)
	for y := -radius + 1; y < radius; y++ {
		for x := -radius + 1; x < radius; x++ {
			i := origin + x + y*side
			c, ok := s.cells[Tile{h.X + x, h.Y + y}]
			if !ok || t-c.Time > 150 || (c.Near == 0 && c.Front < 2) {
				continue
			}
			g.data[i] = c
			cost := 1.
			switch {
			case x*x+y*y <= 4:
				cost = 1
			case c.Pass > 0:
				cost = 1.12
			case c.Front >= 2:
				cost = 1
			case c.Wall >= 2 || c.Clutter >= 10:
				continue
			case c.Wall > 0 || c.Clutter >= 5:
				cost = 3.5
			case c.Clutter > 0:
				cost = 1.6
			}
			g.step[i] = cost
		}
	}
	s.connect(g, t, h)
	for i, w := range g.step {
		g.dist[i] = infinity
		if w == 0 {
			continue
		}
		for _, v := range moves {
			if g.step[i+v] == 0 {
				g.step[i] += .42
			}
		}
	}
	q := queue{{0, origin}}
	g.dist[origin] = 0
	for len(q) > 0 {
		item := heap.Pop(&q).(node)
		i := item.idx
		if item.cost > g.dist[i] || g.data[i].Front >= 2 || item.cost > 232 {
			continue
		}
		// Edges connect only the two mouths. Side walls stay blocked.
		for _, link := range g.links[i] {
			k := link.other(i)
			cost := at(k).Sub(at(i)).Norm()/grid + 1
			if next := item.cost + cost; next < g.dist[k] {
				g.dist[k] = next
				g.parent[k] = i
				heap.Push(&q, node{next, k})
			}
		}
		for a, v := range moves {
			k := i + v
			cost := g.step[k]
			if cost == 0 {
				continue
			}
			if a >= 4 {
				dx := k%side - i%side
				if g.step[i+dx] == 0 || g.step[k-dx] == 0 {
					continue
				}
				cost *= math.Sqrt2
			}
			if d := item.cost + cost; d < g.dist[k] {
				g.dist[k] = d
				g.parent[k] = i
				heap.Push(&q, node{d, k})
			}
		}
	}
	return g
}
func (g *field) arc(i int) int {
	if i%side < 6 || i%side >= side-6 || i/side < 6 || i/side >= side-6 {
		return 0
	}
	// Count support along an extended edge, rejecting small blue icons.
	n, count, maxsep := 0, 0, 0
	for y := -5; y <= 5; y++ {
		for x := -5; x <= 5; x++ {
			if d := x*x + y*y; d <= 28 {
				j := i + x + y*side
				c := g.data[j]
				if c.Front >= 2 {
					n += min(6, c.Front)
					count++
					maxsep = max(maxsep, d)
				}
			}
		}
	}
	if count < 6 || maxsep < 13 {
		return 0
	}
	return n
}
func (g *field) direct(v Pt) bool {
	steps := max(1, round(v.Norm()/1.6))
	for j := 1; j < steps; j++ {
		u := tile(v.Scale(float64(j) / float64(steps)))
		k := origin + u.X + side*u.Y
		if g.step[k] == 0 || g.data[k].Front >= 2 || (g.step[k] >= 3.5 && j > 3) {
			return false
		}
	}
	return true
}
func (s *Navigator) route(t int, d *Decision) {
	d.Mode = "NO_ROUTE"
	g := s.plan(t)
	for _, p := range g.passages {
		for i := range d.Doors {
			if d.Doors[i].ID == p.id {
				d.Doors[i].Connected = true
				d.Doors[i].A = at(p.a).Add(s.p)
				d.Doors[i].B = at(p.b).Add(s.p)
			}
		}
	}
	best, idx := -infinity, 0
	var choices [24]approach
	coverage := s.coverage()
	walked := s.walkedBefore(t)
	heading, progress := s.arrival(), s.progressVector()
	clearSpurs := s.recentReversal()
	progressWeight, headingWeight := 11., 8.
	if clearSpurs {
		progressWeight, headingWeight = 4, 3
	}
	var exits options
	var sweep spread
	weakBest, weakIdx, weakSupport := -infinity, 0, 0
	anchor := s.p
	for i, c := range g.data {
		if c.Front < 2 || g.dist[i] >= 80 || t-c.Time > 44 {
			continue
		}
		target := anchor.Add(at(i))
		offset := target.Sub(s.p)
		if offset.Norm() < 53 {
			continue
		}
		arc := g.arc(i)
		weak := arc < 27 || (arc < 38 && g.dist[i] > 42)
		if weak && (c.Time != t || g.dist[i] > 48 || !s.corroborated(t, target)) {
			continue
		}
		// Downrank or reject locations already covered by recent travel.
		nearest := infinity
		for j := 0; j < len(s.history)-1; j++ {
			nearest = min(nearest, s.history[j].Sub(target).Norm())
		}
		if nearest < 50 {
			continue
		}
		d.Options++
		outer := coverage.outer(offset)
		if outer && !weak && t == c.Time {
			gatherChoice(&choices, offset, arc, g.dist[i])
		}
		dir := offset.Unit()
		evidence := float64(min(80, arc))*.31 - g.dist[i]*.68 + min(nearest, 95)*.18
		if c.Time < t {
			evidence -= 6 + .1*float64(t-c.Time)
		}
		overlap := g.overlap(i)
		score := evidence + progressWeight*progress.Dot(dir) + headingWeight*heading.Dot(dir)
		// Clear an adjacent spur while passing its entrance. A distant,
		// poorly supported or already travelled path gets no turn bonus.
		first := firstStep(g, i)
		if clearSpurs && c.Time == t && !weak && overlap <= 2 && g.dist[i] <= 44 && first.Dot(dir) >= .78 {
			score += sidePriority(heading, dir)
		}
		score -= overlap + 1.8*walked.shared(g, i)
		if t-s.chosen <= 3 {
			score += max(0., 12-s.target.Sub(target).Norm()*.18)
			score += 5 * dir.Dot(s.dir)
			if t-s.chosen == 1 {
				// Prefer a similar first turn only among current candidates.
				score += 5 * first.Dot(s.dir)
			}
		}
		if !weak {
			// Do not use heading inertia or the previous chosen direction
			// to determine whether the geometry itself is ambiguous.
			exits.push(g, i, evidence)
			sweep.add(g, i)
		}
		if weak {
			if score > weakBest {
				weakBest = score
				weakIdx = i
				weakSupport = arc
			}
		} else if score > best {
			best, idx = score, i
			d.Arc = arc
		}
	}
	s.catalogue(t, choices)
	for _, b := range s.todo.items {
		if s.unseen(t, b) {
			d.Available++
		}
	}
	if (idx == 0 || !coverage.outer(at(idx))) && (weakIdx == 0 || !coverage.outer(at(weakIdx))) {
		s.todo.quiet++
	} else {
		s.todo.quiet = 0
	}
	d.NearBest, d.Lead = exits.ambiguity(g, idx)
	d.Wide = sweep.wide(g, idx)
	if (idx == 0 || g.data[idx].Time < t || g.dist[idx] > 44) && s.approaching(t, g, d) {
		s.finish(t, d, "EXPLORE")
		return
	}
	if idx == 0 {
		// Even with no visible edge, an earlier fork may still be reachable.
		// Do not displace a corroborated short edge with a speculative return.
		if s.revisit(t, g, d) || (weakIdx == 0 && s.backToJunction(t, g, d, coverage)) {
			s.finish(t, d, "RETURN")
			return
		}
		if weakIdx == 0 {
			if s.approachOcclusion(t, g, d) {
				s.finish(t, d, "EXPLORE")
			}
			return
		}
		idx = weakIdx
		d.Arc = weakSupport
		d.ShortEdge = true
	}
	if !coverage.outer(at(idx)) {
		if g.overlap(idx) >= 6 && s.backToJunction(t, g, d, coverage) {
			s.finish(t, d, "RETURN")
			return
		}
		d.Enclosed = true
	}
	d.Local = g.data[idx].Time == t
	d.Shared = grid * walked.shared(g, idx)
	d.Target = anchor.Add(at(idx))
	d.Cost = g.dist[idx]
	var aim Pt
	for i := idx; i != origin; {
		v := at(i)
		parent := g.parent[i]
		d.Path = append(d.Path, v)
		if link, ok := g.connector(i, parent); ok {
			d.Via = append(d.Via, link.id)
			d.Path = append(d.Path, link.center)
			// Enter through the near mouth. Once in its immediate vicinity
			// continue to the far mouth instead of reversing to touch a grid cell.
			entry := at(parent)
			aim = Pt{}
			if entry.Norm() <= 21 && link.center.Norm() <= 31 && v.Norm() >= 12 && mathAbsCross(link.center, v.Sub(entry).Unit()) < 17 {
				aim = v.Unit().Scale(min(v.Norm(), 41.))
				d.Through = link.id
				break
			}
		} else if aim == (Pt{}) && v.Norm() <= 43 && g.direct(v) {
			aim = v
		}
		i = parent
	}
	d.Aim = aim
	if aim.Norm() < 12 {
		d.Path = nil
		return
	}

	d.Mode = "EXPLORE"
	if g.data[idx].Time < t || d.Cost > 44 || d.Shared >= 24 {
		d.Mode = "RETURN"
	}
	if d.Cost > 46 && d.Aim.Unit().Dot(d.Target.Sub(s.p).Unit()) < .1 {
		d.Mode = "NO_ROUTE"
		d.Path = nil
		return
	}
	s.finish(t, d, d.Mode)
}
func (s *Navigator) finish(t int, d *Decision, mode string) {
	d.Mode = mode
	d.Angle = d.Aim.angle()
	if t-s.chosen == 1 && d.Aim.Unit().Dot(s.dir) < -.28 {
		d.Mode = "RECHECK"
		d.Path = nil
		return
	}

	// Expose what the arrow is actually trying to reach. A doorway can
	// appear in Via but an icon can never replace the exploration target.
	switch {
	case d.Probe:
		d.Goal = "passage_probe"
	case d.Tentative:
		d.Goal = "occlusion"
	case d.Trail:
		d.Goal = "frontier_viewpoint"
	default:
		d.Goal = "frontier"
	}
	d.Shape, d.Basis = s.confidence(t, *d)
	s.target = d.Target
	s.dir = d.Aim.Unit()
	s.chosen = t
}
