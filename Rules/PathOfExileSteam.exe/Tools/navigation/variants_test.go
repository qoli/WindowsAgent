//go:build !windows

package main

import (
	"math"
	"math/rand"
	"sort"
)

func generatedVariant(kind string, seed int) *labWorld {
	f := map[string]int{"ring": 7, "comb": 8, "rooms": 9, "irregular": 10}[kind]
	if f == 0 {
		panic(kind)
	}
	r := rand.New(rand.NewSource(int64(seed*163 + f)))
	m := &labWorld{size: 1560, kind: kind, seed: seed, widthPx: 30 + r.Intn(24), rotation: r.Intn(360), pitch: 96 + r.Intn(26), fog: 61 + r.Intn(26), doors: map[edgeID]bool{}, variant: true}
	m.ink = make([]uint8, m.size*m.size)
	m.explored = make([]bool, len(m.ink))
	theta := float64(m.rotation) * math.Pi / 180
	sn, cs := math.Sincos(theta)
	add := func(x, y float64) int {
		i := len(m.at)
		m.at = append(m.at, Pt{float64(m.size/2) + math.Round(x*cs-y*sn), float64(m.size/2) + math.Round(x*sn+y*cs)})
		m.adj = append(m.adj, nil)
		return i
	}
	link := func(a, b int) {
		for _, k := range m.adj[a] {
			if b == k {
				panic("duplicate")
			}
		}
		m.adj[a] = append(m.adj[a], b)
		m.adj[b] = append(m.adj[b], a)
		rate := map[string]float64{"ring": .14, "comb": .08, "rooms": .25, "irregular": .6}[kind]
		if r.Float64() < rate {
			m.doors[pairID(a, b)] = true
		}
	}
	spacing := float64(m.pitch)
	jitter := func() float64 { return float64(r.Intn(21) - 10) }
	switch kind {
	case "ring":
		rad := spacing * 2
		addPolar := func(i int, dist float64) int {
			theta := float64(i) * math.Pi / 6
			return add(dist*math.Cos(theta), dist*math.Sin(theta))
		}
		for i := 0; i < 12; i++ {
			addPolar(i, rad)
		}
		for i := 0; i < 12; i++ {
			link(i, (i+1)%12)
			if i%2 == 0 {
				link(i, addPolar(i, rad-spacing+jitter()))
			}
			if r.Float64() < .72 {
				link(i, addPolar(i, rad+spacing+jitter()))
			}
		}
	case "comb":
		for i := 0; i < 8; i++ {
			add((float64(i)-3.5)*spacing, 0)
		}
		for i := 0; i < 8; i++ {
			if i > 0 {
				link(i-1, i)
			}
			for _, d := range []float64{-1, 1} {
				n := r.Intn(3)
				p := i
				for j := 0; j < n; j++ {
					q := add((float64(i)-3.5)*spacing+jitter(), d*(float64(j+1)*spacing+jitter()))
					link(p, q)
					p = q
				}
			}
		}
	case "rooms":
		for y := 0; y < 6; y++ {
			for x := 0; x < 6; x++ {
				add((float64(x)-2.5)*spacing, (float64(y)-2.5)*spacing)
			}
		}
		for k := 0; k < 9; k++ {
			i := (k/3)*12 + (k%3)*2
			link(i, i+1)
			link(i, i+6)
			link(i+1, i+7)
			link(i+6, i+7)
			if k%3 < 2 {
				x := i + 1 + r.Intn(2)*6
				link(x, x+1)
			}
			if k < 6 {
				x := i + 6 + r.Intn(2)
				link(x, x+6)
			}
		}
	case "irregular":
		for y := 0; y < 6; y++ {
			for x := 0; x < 5; x++ {
				i := y*5 + x
				add((float64(x)-2)*spacing+jitter(), (float64(y)-2.5)*spacing+jitter())
				if i == 0 {
					continue
				}
				if y == 0 {
					link(i, i-1)
				} else if x == 0 {
					link(i, i-5)
				} else {
					a, b := i-1, i-5
					if r.Intn(2) == 0 {
						a, b = b, a
					}
					link(i, a)
					if r.Float64() < .42 {
						link(i, b)
					}
				}
			}
		}
	}
	for i := range m.at {
		sort.Ints(m.adj[i])
		if len(m.adj[i]) == 0 {
			panic("empty")
		}
	}
	m.start = r.Intn(len(m.at))
	m.raster()
	return m
}
func (m *labWorld) widenRooms() {
	if m.kind != "rooms" {
		return
	}
	for k, p := range m.at {
		r := 30 + (m.seed+7*k)%12
		for y := -r; y <= r; y++ {
			for x := -r; x <= r; x++ {
				if x*x+y*y <= r*r {
					m.ink[int(p.X)+x+(int(p.Y)+y)*m.size] = floorInk
				}
			}
		}
	}
}
