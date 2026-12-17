//go:build !windows

// Abstract maze test. No file or API access to the PC, game or recordings.
package main

import (
	"math"
	"math/rand"
	"sort"
)

type edgeID [2]int

func pairID(a, b int) edgeID { return edgeID{min(a, b), max(a, b)} }

type labWorld struct {
	variant                              bool
	kind                                 string
	seed                                 int
	at                                   []Pt
	adj                                  [][]int
	doors                                map[edgeID]bool
	start, widthPx, pitch, rotation, fog int
	size                                 int
	ink                                  []uint8
	explored                             []bool
}

const (
	emptyInk uint8 = iota
	floorInk
	outlineInk
	roofInk
	doorInk
)

func makeMaze(kind string, seed int) *labWorld {
	f := map[string]int{"tree": 1, "loop": 2, "choke": 3, "door": 4}[kind]
	if f == 0 {
		return generatedVariant(kind, seed)
	}
	r := rand.New(rand.NewSource(int64(seed*137 + f)))
	w, h := 5+r.Intn(2), 5+r.Intn(2)
	m := &labWorld{kind: kind, seed: seed, adj: make([][]int, w*h), start: r.Intn(w * h), widthPx: 36 + r.Intn(17), pitch: 92 + r.Intn(29), rotation: r.Intn(360), fog: 69 + r.Intn(10), doors: make(map[edgeID]bool), size: 1360}
	n := m.size * m.size
	m.ink = make([]uint8, n)
	m.explored = make([]bool, n)
	theta := float64(m.rotation) * math.Pi / 180
	sn, cs := math.Sincos(theta)
	var edges []edgeID
	bridge := r.Intn(h)
	split := w / 2
	for i := 0; i < w*h; i++ {
		x, y := i%w, i/w
		a, b := (float64(x)-float64(w-1)*.5)*float64(m.pitch), (float64(y)-float64(h-1)*.5)*float64(m.pitch)
		m.at = append(m.at, Pt{math.Round(a*cs-b*sn) + float64(m.size/2), math.Round(a*sn+b*cs) + float64(m.size/2)})
		if x+1 < w && (kind != "choke" || x+1 != split || y == bridge) {
			edges = append(edges, edgeID{i, i + 1})
		}
		if y+1 < h {
			edges = append(edges, edgeID{i, i + w})
		}
	}
	// Random spanning tree. Add non-tree links according to topology.
	r.Shuffle(len(edges), func(i, j int) { edges[i], edges[j] = edges[j], edges[i] })
	roots := make([]int, w*h)
	for i := range roots {
		roots[i] = i
	}
	find := func(i int) int {
		for roots[i] != i {
			i = roots[i]
		}
		return i
	}
	p := map[string]float64{"tree": 0, "loop": .76, "choke": .57, "door": .28}[kind]
	for _, e := range edges {
		a, b := e[0], e[1]
		u, v := find(a), find(b)
		if u == v && r.Float64() >= p {
			continue
		}
		roots[u] = v
		m.adj[a] = append(m.adj[a], b)
		m.adj[b] = append(m.adj[b], a)
		if kind == "door" && r.Float64() < .46 {
			m.doors[e] = true
		}
	}
	if kind == "door" && len(m.doors) == 0 {
		m.doors[edges[0]] = true
	}
	for i, list := range m.adj {
		if len(list) == 0 || find(i) != find(0) {
			panic("disconnected maze")
		}
		sort.Ints(list)
	}
	m.raster()
	return m
}
func (m *labWorld) raster() {
	W := m.size
	for a, list := range m.adj {
		for _, b := range list {
			if b < a {
				continue
			}
			u, v := m.at[a], m.at[b]
			span := v.Sub(u)
			along := span.Unit()
			half := m.widthPx / 2
			for y := int(min(u.Y, v.Y)) - half; y <= int(max(u.Y, v.Y))+half; y++ {
				for x := int(min(u.X, v.X)) - half; x <= int(max(u.X, v.X))+half; x++ {
					q := Pt{float64(x), float64(y)}.Sub(u)
					if q.Sub(along.Scale(max(0., min(q.Dot(along), span.Norm())))).Norm() <= float64(half) {
						m.ink[y*W+x] = floorInk
					}
				}
			}
		}
	}
	m.widenRooms()
	for k, v := range m.ink {
		if v != floorInk {
			continue
		}
		for _, gap := range []int{-2, 2, -2 * W, 2 * W} {
			if m.ink[k+gap] == emptyInk {
				m.ink[k] = outlineInk
				break
			}
		}
	}
	var ordered []edgeID
	for e := range m.doors {
		ordered = append(ordered, e)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i][0] == ordered[j][0] {
			return ordered[i][1] < ordered[j][1]
		}
		return ordered[i][0] < ordered[j][0]
	})
	for _, e := range ordered {
		p, q := m.at[e[0]], m.at[e[1]]
		mid, unit := p.Add(q).Scale(.5), q.Sub(p).Unit()
		for y := round(mid.Y) - 35; y <= round(mid.Y)+35; y++ {
			for x := round(mid.X) - 35; x <= round(mid.X)+35; x++ {
				delta := Pt{float64(x), float64(y)}.Sub(mid)
				a, b := math.Abs(delta.Dot(unit)), mathAbsCross(delta, unit)
				if a <= 6 && b <= float64(m.widthPx/2) {
					m.ink[y*W+x] = roofInk
				}
				marker := a <= 4 && b <= 8
				if m.variant {
					switch (e[0] + e[1] + m.seed) % 3 {
					case 0:
						marker = delta.Norm() < 6
					case 1:
						marker = math.Abs(delta.X) <= 6 && math.Abs(delta.Y) <= 4
					case 2:
						marker = math.Abs(delta.X)+math.Abs(delta.Y) <= 8
					}
				}
				if marker {
					m.ink[y*W+x] = doorInk
				}
			}
		}
	}
}

// Only expose a circular neighbourhood of each visited pose. The map is retained
// as it scrolls out of view. Hide colour, doors and wall geometry in unknown cells.
func (m *labWorld) frame(p Pt, tick int) *crop {
	x, y := round(p.X), round(p.Y)
	W, h := m.size, m.fog
	for j := -h; j <= h; j++ {
		for i := -h; i <= h; i++ {
			if i*i+j*j <= h*h {
				m.explored[x+i+(y+j)*W] = true
			}
		}
	}
	pixels := new(crop)
	for j := 0; j < height; j++ {
		for i := 0; i < width; i++ {
			key := (x - cx + i) + (y-cy+j)*W
			// Independently varying dark background, sparse map-locked texture.
			hash := uint32(key) * 2654435761
			noise := uint8(((hash ^ uint32(tick*182309)) >> 7) % 13)
			if m.variant {
				hash ^= hash >> 16
				hash *= 0x7feb352d
				hash ^= hash >> 15
				noise = uint8(((hash ^ uint32(tick*182309)) >> 7) % 35)
			}
			col := rgb{17 + noise, 19 + noise, 23 + noise}
			if m.explored[key] {
				switch m.ink[key] {
				case outlineInk:
					col = rgb{115, 119, 151}
					if m.variant {
						col = rgb{142, 143, 172}
					}
				case roofInk:
					col = rgb{161, 163, 179}
				case doorInk:
					col = rgb{225, 162, 50}
					if m.variant {
						col = rgb{214, 165, 72}
					}
				case floorInk:
					col = rgb{31 + noise, 35 + noise, 39 + noise}
					if hash%59 == 0 {
						col = rgb{109, 111, 117}
					}
					if !m.explored[key-3] || !m.explored[key+3] || !m.explored[key+3*W] || !m.explored[key-3*W] {
						col = rgb{36, 144, 192}
						if m.variant {
							col = rgb{59, 130, 175}
						}
					}
				}
			}
			pixels[j*width+i] = col
		}
	}
	for j := -4; j <= 4; j++ {
		for i := -4; i <= 4; i++ {
			if abs(i)+abs(j) <= 3 {
				pixels[(cy+j)*width+cx+i] = rgb{238, 135, 51}
			}
		}
	}
	return pixels
}
