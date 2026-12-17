//go:build !windows

package main

import (
	"fmt"
	"testing"
)

// The grader alone knows the abstract maze. Distance is in minimap pixels.
// A return over a previously traversed edge counts even in reverse. Moving
// to a known node on a new edge is a separate (potential loop) metric.
type progress struct {
	Visited                                      int
	Distance, Retraced, Revisited, DeadEndReturn float64
}

func (m *labWorld) progress(path []int) []progress {
	seen := map[int]bool{path[0]: true}
	edges := make(map[edgeID]bool)
	p := progress{Visited: 1}
	byCount := []progress{p}
	for i, b := range path[1:] {
		a := path[i]
		e := pairID(a, b)
		length := m.at[a].Sub(m.at[b]).Norm()
		p.Distance += length
		if edges[e] {
			p.Retraced += length
			if len(m.adj[a]) == 1 {
				p.DeadEndReturn += length
			}
		}
		edges[e] = true
		if seen[b] {
			p.Revisited += length
			continue
		}
		seen[b] = true
		p.Visited++
		byCount = append(byCount, p)
	}
	return byCount
}

func TestCoverageCostsAtEqualProgress(t *testing.T) {
	m := labWorld{at: []Pt{{0, 0}, {3, 0}, {0, 4}, {-5, 0}}, adj: [][]int{{1, 2, 3}, {0, 2}, {0, 1}, {0}}}
	// The last move occurs after the final discovery. It must not inflate
	// the distance to reach that milestone.
	a := m.progress([]int{0, 3, 0, 1, 0, 2, 1})
	b := m.progress([]int{0, 1, 2, 0, 3})
	if len(a) != 4 || a[2] != (progress{3, 13, 5, 5, 5}) || a[3] != (progress{4, 20, 8, 8, 5}) {
		t.Fatal("wrong cost at first arrival", a)
	}
	if len(b) != 4 || b[3] != (progress{4, 17, 0, 4, 0}) {
		t.Fatal("loop closure counted as the same edge", b)
	}
}

// Count only walkable floor pixels exposed to the simulated sensor by
// the end of this run. Wall outlines, roofs and door icons are excluded.
// This read of the reference raster happens after the final decision.
type floorExposure struct {
	Revealed, Total int
}

func (m *labWorld) exposure() floorExposure {
	var e floorExposure
	for i, ink := range m.ink {
		if ink == floorInk {
			e.Total++
			if m.explored[i] {
				e.Revealed++
			}
		}
	}
	return e
}

func TestExposureCountsOnlyRevealedFloor(t *testing.T) {
	m := labWorld{
		ink:      []uint8{emptyInk, floorInk, outlineInk, doorInk, roofInk, floorInk},
		explored: []bool{true, true, true, true, true, false},
	}
	if e := m.exposure(); e != (floorExposure{1, 2}) {
		t.Fatal(e)
	}
}

// This is an opt-in evaluation on disjoint seeds. For two runs of the
// same case, compare Steps and Visited under the common budget first, then
// compare Progress[min(VisitedA, VisitedB)-1]. Never drop unfinished maps.
func TestCoverageSweep(t *testing.T) {
	runCoverage(t, 145000, 64, false)
	runCoverage(t, 187000, 32, true)
}

func runCoverage(t *testing.T, first, count int, variable bool) {
	dir := mazeOutput(t, fmt.Sprint(first))
	for _, family := range mazeFamilies {
		for seed := first; seed < first+count; seed++ {
			t.Run(fmt.Sprintf("%s_%d", family, seed), func(t *testing.T) {
				t.Parallel()
				m := makeMaze(family, seed)
				guided := m.walkAtSpeed("guided", variable)
				if guided.Steps > 48 || guided.DoorGoals != 0 || len(guided.Path) != guided.Steps+1 {
					t.Fatal("invalid walk")
				}
				milestones := m.progress(guided.Path)
				if len(milestones) != guided.Visited {
					t.Fatal("inconsistent visit count")
				}
				writeCase(t, dir, family, seed, struct {
					Family   string
					Seed     int
					Points   []Pt
					Adj      [][]int
					Guided   walk
					Progress []progress
					Floor    floorExposure
				}{family, seed, m.at, m.adj, guided, milestones, m.exposure()})
			})
		}
	}
}
