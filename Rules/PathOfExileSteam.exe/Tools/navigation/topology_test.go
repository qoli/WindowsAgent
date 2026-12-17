package main

import (
	"math"
	"testing"
)

func TestRegionFloodTreatsFrontierAsTerminal(t *testing.T) {
	g := new(field)
	for x := -6; x <= 6; x++ {
		g.step[origin+x] = 1
	}
	g.data[origin+1].Front = 4
	g.step[origin-6+side] = 1
	g.step[origin-5+side*2] = 1
	r := g.regions()
	left, right := r.label[origin], r.label[origin+2]
	if left == 0 || right == 0 || left == right || r.label[origin+1] != 0 {
		t.Fatal("frontier is not a bridge")
	}
	if r.label[origin-5+side*2] == left {
		t.Fatal("corner cut")
	}
	if !r.patches[left].travelled || r.patches[right].travelled || r.patches[right].front != 1 {
		t.Fatal("wrong region metadata", r.patches)
	}
	if r.connectivity(origin, origin-5) != 0 || r.connectivity(origin, origin+3) == 0 {
		t.Fatal("component rank")
	}
}
func TestCrossWallDirectionIsIndependentOfMapRotation(t *testing.T) {
	for k := 0; k < 16; k++ {
		theta := float64(k) * math.Pi / 16
		axis := Pt{math.Cos(theta), math.Sin(theta)}
		n := Navigator{}
		n.reset()
		mid := axis.Scale(48)
		for y := -32; y <= 32; y++ {
			for x := -32; x <= 32; x++ {
				q := Tile{x, y}
				p := q.point()
				u := p.Sub(mid)
				if mathAbsCross(axis, u) > 23 {
					continue
				}
				c := cell{Time: 12, Near: 13}
				if math.Abs(u.Dot(axis)) <= 7 {
					c.Wall = 4
					c.Clutter = 14
				}
				if math.Abs(u.Dot(axis)-27) <= 2.5 {
					c.Front = 6
				}
				n.cells[q] = c
			}
		}
		n.pins = []pin{{kind: "door", pos: mid, seen: 4, last: 12, baseline: 16}}
		g := n.plan(12)
		if len(g.passages) != 1 {
			t.Fatalf("no mouths at rotation %d", k)
		}
		link := g.passages[0]
		if math.Abs(link.axis.Dot(axis)) < math.Cos(math.Pi/5) {
			t.Fatalf("parallel to wall at rotation %d: %+v", k, link)
		}
		if g.dist[link.a] == infinity || g.dist[link.b] == infinity {
			t.Fatal("not connected")
		}
		if g.step[fieldIndex(mid)] != 0 {
			t.Fatal("wall was cleared")
		}
	}
}
func TestOverlapUsesMeasuredTrackAndOnlyNearPath(t *testing.T) {
	g := new(field)
	for j := 1; j <= 25; j++ {
		for _, sign := range []int{-1, 1} {
			k := origin + j*sign
			g.parent[k] = k - sign
			g.data[k].Near = 40
			if sign < 0 || j < 4 || j > 16 {
				g.data[k].Pass = 40
			}
		}
	}
	if score := g.overlap(origin - 25); score != 13 {
		t.Fatal(score)
	}
	if g.overlap(origin+25) != 0 {
		t.Fatal("unvisited direction penalized")
	}
}
func TestCorridorHasNoImplicitDirectionWhenObstructionIsRound(t *testing.T) {
	b := barrier{xx: 4, yy: 4, n: 8}
	for _, v := range []Pt{{1, 0}, {0, 1}, {.6, .8}} {
		if math.Abs(b.normalSupport(v)) > 1e-9 {
			t.Fatal(v)
		}
	}
	if (barrier{yy: 1, n: 1}).normalSupport(Pt{1, 0}) != 0 {
		t.Fatal("single pixel biased opening")
	}
}
