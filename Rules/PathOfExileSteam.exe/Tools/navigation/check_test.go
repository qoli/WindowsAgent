//go:build !windows

package main

import (
	"reflect"
	"testing"
)

func TestBenchDoesNotLeakFutureGeometry(t *testing.T) {
	for _, family := range mazeFamilies {
		a, b := makeMaze(family, 81000), makeMaze(family, 81000)
		if !reflect.DeepEqual(a, b) {
			t.Fatal("non-repeatable generation")
		}
		p := a.at[a.start]
		x := a.frame(p, 1)
		for i := range a.ink {
			if !a.explored[i] {
				b.ink[i] = doorInk
			}
		}
		if *x != *b.frame(p, 1) {
			t.Fatal("revealed unknown geometry")
		}
		if !inspect(x).visible() {
			t.Fatal("missing orange locator")
		}
		e := a.reference()
		for i := 1; i < len(e); i++ {
			legal := false
			for _, v := range a.adj[e[i-1]] {
				if v == e[i] {
					legal = true
				}
			}
			if !legal {
				t.Fatal("nonadjacent DFS step")
			}
		}
	}
}
func TestBenchScoresJunctionsAndDeadEnds(t *testing.T) {
	m := labWorld{at: []Pt{{0, 0}, {100, 0}, {0, -100}}, adj: [][]int{{1, 2}, {0}, {0}}}
	seen := map[int]bool{0: true, 1: true}
	d := Decision{Mode: "EXPLORE", Shape: solid, Aim: Pt{0, -40}, Angle: -90}
	a := m.measure(0, 1, 1000, d, seen)
	if !a.Fresh || !a.Legal || a.Back || a.New != 1 || a.Skip {
		t.Fatal(a)
	}
	d.Angle = 0
	b := m.measure(0, 1, 1001, d, seen)
	if b.Fresh || !b.Legal || !b.Back || b.New != 1 {
		t.Fatal(b)
	}
	d.Angle = 180
	c := m.measure(1, 0, 1002, d, seen)
	if c.Fresh || !c.Legal || !c.Back || c.New != 0 {
		t.Fatal(c)
	}
	d.Angle = 90
	q := m.measure(0, 1, 1003, d, seen)
	if q.Legal || q.Fresh || q.Skip {
		t.Fatal(q)
	}
	d.Shape = hidden
	d.Mode = "HIDE"
	e := m.measure(0, 1, 1004, d, seen)
	if !e.Skip || e.Legal || e.Fresh {
		t.Fatal(e)
	}
}
