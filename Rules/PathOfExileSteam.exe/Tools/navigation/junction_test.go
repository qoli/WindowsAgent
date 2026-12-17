package main

import (
	"math"
	"testing"
)

func TestFootprintSeparatesEnclosedPocketFromUnvisitedExterior(t *testing.T) {
	var n Navigator
	n.reset()
	center := Pt{104, 0}
	for i := 0; i < 32; i++ {
		f := float64(i) * math.Pi / 16
		n.history = append(n.history, center.Add(Pt{96 * math.Cos(f), 96 * math.Sin(f)}))
	}
	n.history = append(n.history, n.p)
	c := n.coverage()
	if c.outer(center) || !c.outer(Pt{320, 0}) || !c.outer(Pt{-320, 0}) {
		t.Fatal("wrong interior classification")
	}
	// Removing one side of the ring exposes an exterior path.
	open := n.history[:0]
	for _, p := range n.history {
		if p.X <= center.X {
			open = append(open, p)
		}
	}
	n.history = open
	if !n.coverage().outer(center) {
		t.Fatal("open bay counted as enclosed")
	}
	n.reset()
	if !n.coverage().outer(center) {
		t.Fatal("area change kept footprint")
	}
}

func TestJunctionRequiresParallaxAndRetires(t *testing.T) {
	collect := func(n *Navigator, tick int, x float64) {
		n.p = Pt{x, 0}
		var f [24]approach
		gatherChoice(&f, Pt{100 - x, 0}, 60, 25)
		f[1] = f[0] // two sectors in one image do not count twice
		n.catalogue(tick, f)
	}
	var n Navigator
	n.reset()
	collect(&n, 1, 0)
	collect(&n, 2, 0)
	if len(n.todo.items) != 1 || n.todo.items[0].seen != 2 || n.todo.items[0].credible() {
		t.Fatal(n.todo.items)
	}
	collect(&n, 3, 20)
	b := n.todo.items[0]
	if !n.unseen(3, b) || n.unseen(600, b) {
		t.Fatal("time bound", b)
	}
	n.history = []Pt{{99, 0}}
	if n.unseen(3, b) {
		t.Fatal("already visited")
	}
	n.history = nil
	n.catalogue(4, [24]approach{})
	if len(n.todo.items) != 1 || n.todo.items[0].credible() {
		t.Fatal("missing evidence still considered reliable")
	}
	n.catalogue(5, [24]approach{})
	if len(n.todo.items) != 0 {
		t.Fatal("missing twice")
	}
	collect(&n, 6, 0)
	collect(&n, 7, 20)
	n.p = Pt{82, 0}
	n.catalogue(8, [24]approach{})
	if len(n.todo.items) != 0 {
		t.Fatal("visited branch retained")
	}
	collect(&n, 9, 0)
	n.reset()
	if len(n.todo.items) != 0 || n.todo.id != 0 {
		t.Fatal("map reset")
	}
}

func TestReturnToJunctionUsesTraceStopsAtObservedView(t *testing.T) {
	var n Navigator
	n.reset()
	n.trail = []stepSample{{10, Pt{100, 0}, false}, {11, Pt{67, 0}, true}, {12, Pt{32, 0}, true}, {13, Pt{}, true}}
	for _, p := range n.trail {
		n.history = append(n.history, p.p)
	}
	b := junction{id: 7, view: Pt{100, 0}, target: Pt{180, 0}, seen: 2, last: 10, viewTime: 10, arc: 60, baseline: 20, approachCost: 22}
	n.todo.items = []junction{b}
	n.todo.quiet = 2
	g := new(field)
	for i := range g.step {
		g.step[i] = 1
	}
	c := n.coverage()
	frame := Decision{R: registration{Peak: .4, Ratio: 8}}
	d := frame
	if !n.backToJunction(13, g, &d, c) || !d.Trail || d.Junction != 7 || d.Path[0] != b.view || d.Target != b.target || d.Aim.X < 20 || d.Aim.X > 42 {
		t.Fatal(d)
	}
	n.finish(13, &d, "RETURN")
	if d.Shape != hollow || d.Basis != "UNVISITED_JUNCTION" {
		t.Fatal(d)
	}
	d = frame
	d.Relock = 10
	if n.backToJunction(13, g, &d, c) {
		t.Fatal("relock shortcut")
	}
	d = frame
	d.R.Peak = .1
	if n.backToJunction(13, g, &d, c) {
		t.Fatal("weak registration")
	}
	d = frame
	n.todo.quiet = 1
	if n.backToJunction(13, g, &d, c) {
		t.Fatal("early switch")
	}
	n.todo.quiet = 2
	n.trail[2].linked = false
	if n.backToJunction(13, g, &d, c) {
		t.Fatal("disconnected trace crossed")
	}
	n.trail[2].linked = true
	n.todo.items[0].viewTime = 8
	if n.backToJunction(13, g, &d, c) {
		t.Fatal("missing viewpoint")
	}
}

func TestEnclosedOrInferredRouteNeverSolid(t *testing.T) {
	n := Navigator{chosen: 9, dir: Pt{1, 0}}
	d := Decision{Mode: "EXPLORE", Local: true, Arc: 60, Lead: 12, Cost: 20, R: registration{Peak: .5, Ratio: 8}, Aim: Pt{34, 0}}
	if shape, _ := n.confidence(10, d); shape != solid {
		t.Fatal("control")
	}
	d.Enclosed = true
	if shape, why := n.confidence(10, d); shape != hollow || why != "INNER_FRONTIER" {
		t.Fatal(shape, why)
	}
	d.Enclosed = false
	d.Junction = 8
	if shape, why := n.confidence(10, d); shape != hollow || why != "UNVISITED_JUNCTION" {
		t.Fatal(shape, why)
	}
}

func TestEndgameExcludesQuestDoorAndTransitionsAsGoals(t *testing.T) {
	var n Navigator
	n.reset()
	n.history = []Pt{{-15, 0}, {}}
	n.pins = []pin{
		{kind: "quest", seen: 4, pos: Pt{0, -80}, last: 12},
		{kind: "door", seen: 5, pos: Pt{0, 80}, last: 12},
		{kind: "transition", seen: 3, pos: Pt{-80, 0}, last: 12},
		{kind: "transition", seen: 3, pos: Pt{0, -60}, last: 12, reached: true},
	}
	for y := -24; y <= 24; y++ {
		for x := -24; x <= 24; x++ {
			n.cells[Tile{x, y}] = cell{Near: 1, Time: 12}
		}
	}
	var d Decision
	n.route(12, &d)
	if d.Mode != "NO_ROUTE" || d.Goal != "" || d.Show() {
		t.Fatal("routed to a marker", d)
	}
	for y := -6; y <= 6; y++ {
		n.cells[Tile{18, y}] = cell{Near: 1, Time: 13, Front: 6}
	}
	d = Decision{}
	n.route(13, &d)
	if d.Mode != "EXPLORE" || d.Goal != "frontier" || d.Aim.X < 20 || d.Target.X != 72 {
		t.Fatal("marker displaced an unexplored branch", d)
	}
}
