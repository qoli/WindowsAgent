package main

import "testing"

// Stand at a crossroad reached from the left. Open fronts sit on the
// right and below. The world axes, positions and remembered travel are
// the only data used by the planner.
func forkScene() *Navigator {
	var n Navigator
	n.reset()
	n.trail = []stepSample{{13, Pt{-76, 0}, false}, {14, Pt{-119, 0}, true}, {15, Pt{-72, 0}, true}, {16, Pt{-36, 0}, true}, {17, Pt{}, true}}
	for _, sample := range n.trail {
		n.history = append(n.history, sample.p)
	}
	for y := -22; y <= 22; y++ {
		for x := -22; x <= 22; x++ {
			c := cell{Time: 17, Near: 18}
			if x == 18 && abs(y) <= 6 || y == 18 && abs(x) <= 6 {
				c.Front = 6
			}
			n.cells[Tile{x, y}] = c
		}
	}
	return &n
}

func TestSweepClearsSideBeforeContinuing(t *testing.T) {
	n := forkScene()
	var d Decision
	n.route(17, &d)
	if d.Mode != "EXPLORE" || d.Target.Y != 72 || d.Aim.Y < 20 || d.Goal != "frontier" {
		t.Fatal("passed a nearby side branch", d)
	}
	// The player returned from the spur. Do not take this return for the
	// direction in which the main corridor was first approached.
	n.trail = append(n.trail, stepSample{18, Pt{0, 33}, true}, stepSample{19, Pt{0, 66}, true},
		stepSample{20, Pt{0, 33}, true}, stepSample{21, Pt{}, true})
	if axis := n.arrival(); axis != (Pt{1, 0}) {
		t.Fatal("replaced first approach", axis)
	}
	for _, sample := range n.trail[5:] {
		n.history = append(n.history, sample.p)
	}
	d = Decision{}
	n.route(21, &d)
	if !d.Show() || d.Target.X != 72 {
		t.Fatal("offered the cleared spur again", d)
	}
	n.trail[3].linked = false
	if n.arrival() != (Pt{}) || sidePriority(n.arrival(), Pt{0, 1}) != 0 {
		t.Fatal("inferred a heading through a gap")
	}
}

func TestSweepDoesNotPayForATurnThroughOldTravel(t *testing.T) {
	n := forkScene()
	// Recent travel is ignored by the broad retrace cost. Old travel is
	// scored even if it only overlaps the first leg to a distant frontier.
	n.trail = append([]stepSample{{2, Pt{0, 41}, false}, {3, Pt{0, 58}, true}}, n.trail...)
	old := n.walkedBefore(17)
	g := n.plan(17)
	if old.shared(g, origin+18*side) < 6 || old.shared(g, origin+18) != 0 || old[origin-9] {
		t.Fatal("old trail, fresh approach or adjacent route misclassified")
	}
	var d Decision
	n.route(17, &d)
	if !d.Show() || d.Target.X != 72 {
		t.Fatal("repeated travel overrode a nearby alternative", d)
	}
	// A real return is still allowed when the other direction disappears.
	for y := -6; y <= 6; y++ {
		delete(n.cells, Tile{18, y})
	}
	n.chosen = -100
	d = Decision{}
	n.route(17, &d)
	if d.Mode != "RETURN" || d.Shape != hollow || d.Basis != "RETRACE" || d.Shared < 24 {
		t.Fatal("necessary retrace was hidden or overconfident", d)
	}
}

func TestEmptyViewReturnsOnlyAlongWitnessedBranch(t *testing.T) {
	var n Navigator
	n.reset()
	n.trail = []stepSample{{10, Pt{100, 0}, false}, {11, Pt{67, 0}, true}, {12, Pt{32, 0}, true}, {13, Pt{}, true}}
	for _, sample := range n.trail {
		n.history = append(n.history, sample.p)
	}
	for x := -5; x <= 29; x++ {
		for y := -6; y <= 6; y++ {
			n.cells[Tile{x, y}] = cell{Time: 13, Near: 14}
		}
	}
	n.todo.items = []junction{{id: 8, view: Pt{100, 0}, target: Pt{180, 0}, seen: 3, last: 10, viewTime: 10, arc: 65, baseline: 21, approachCost: 22}}
	n.todo.quiet = 1
	frame := Decision{R: registration{Peak: .4, Ratio: 8}}
	d := frame
	n.route(13, &d)
	if d.Options != 0 || d.Junction != 8 || d.Mode != "RETURN" || d.Shape != hollow || d.Goal != "frontier_viewpoint" || d.Path[0] != (Pt{100, 0}) {
		t.Fatal("no return to a supported branch", d)
	}
	n.trail[2].linked = false
	d = frame
	n.route(13, &d)
	if d.Show() || d.Goal != "" {
		t.Fatal("invented a connection", d)
	}
}

func TestSpurPriorityNeedsObservedReturn(t *testing.T) {
	n := forkScene()
	if !n.recentReversal() {
		t.Fatal("missed recorded U-turn")
	}
	n.trail = n.trail[2:]
	n.history = n.history[2:]
	n.trail[0].linked = false
	if n.recentReversal() {
		t.Fatal("straight motion treated as a reversal")
	}
	var d Decision
	n.route(17, &d)
	if !d.Show() || d.Target.X != 72 {
		t.Fatal("interrupted an open sweep", d)
	}
	n = forkScene()
	n.trail[len(n.trail)-1].linked = false
	if n.recentReversal() {
		t.Fatal("reused a reversal across a gap")
	}
	n.trail = []stepSample{{1, Pt{}, false}, {2, Pt{7, 0}, true}, {3, Pt{}, true}}
	if n.recentReversal() {
		t.Fatal("jitter counted as backtracking")
	}
}
