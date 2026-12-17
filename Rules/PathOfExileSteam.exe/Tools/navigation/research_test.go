package main

import (
	"image/color"
	"math"
	"testing"
)

func TestConfidenceShapeAndSeparation(t *testing.T) {
	n := Navigator{chosen: 9, dir: Pt{1, 0}}
	d := Decision{Mode: "EXPLORE", Aim: Pt{40, 0}, Arc: 58, Cost: 23, Local: true, R: registration{Peak: .49, Ratio: 8}, Lead: 14, NearBest: 1}
	cases := []struct {
		name, shape string
		change      func(*Decision)
	}{
		{"sustained", solid, func(d *Decision) {}},
		{"no route", hidden, func(d *Decision) { d.Mode = "NO_ROUTE" }},
		{"rotated", hollow, func(d *Decision) { d.Aim = Pt{0, 40} }},
		{"one side", hollow, func(d *Decision) { d.Probe = true }},
		{"weak edge", hollow, func(d *Decision) { d.ShortEdge = true }},
		{"wide arc", hollow, func(d *Decision) { d.Wide = true }},
		{"two competitive paths", hollow, func(d *Decision) { d.Lead = 3 }},
		{"relock", hollow, func(d *Decision) { d.Relock = 5 }},
		{"unclear", hollow, func(d *Decision) { d.R.Ratio = 1.1 }},
		{"door not visible", hollow, func(d *Decision) { d.Through = 1; d.Doors = []DoorObservation{{ID: 1, Connected: true, Frames: 6}} }},
		{"confirmed passage", solid, func(d *Decision) {
			d.Through = 1
			d.Doors = []DoorObservation{{ID: 1, Connected: true, Frames: 6, OnMap: true}}
		}},
		{"route to earlier branch", solid, func(d *Decision) { d.Trail = true; d.ReturnVia = 1; d.Path = []Pt{{36, 0}, {19, 0}} }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := d
			c.change(&r)
			if shape, basis := n.confidence(10, r); shape != c.shape {
				t.Fatalf("%s %s", shape, basis)
			}
		})
	}
	n.trail = []stepSample{{8, Pt{}, false}, {9, Pt{-30, 0}, true}, {10, Pt{}, true}}
	if shape, reason := n.confidence(10, d); shape != hollow || reason != "REVERSAL" {
		t.Fatal(shape, reason)
	}
	if shape, _ := n.confidence(11, d); shape != hollow {
		t.Fatal("unconfirmed after gap")
	}
}
func TestHollowCenterAndPlayerClear(t *testing.T) {
	for _, m := range []string{"EXPLORE", "RETURN", "LANDMARK"} {
		for _, rad := range []float64{0, math.Pi / 2, math.Pi, math.Pi * 1.25, 5.5} {
			v := Pt{math.Cos(rad), math.Sin(rad)}
			for _, shape := range []string{solid, hollow} {
				for _, size := range []int{104, 138} {
					img := glyph(Decision{Aim: v.Scale(40), Mode: m, Shape: shape}, size)
					sample := func(f float64) color.RGBA {
						return img.RGBAAt(size/2+round(v.X*f*float64(size)/104), size/2+round(v.Y*f*float64(size)/104))
					}
					if (sample(30).A > 160) != (shape == solid) || sample(43).A < 100 {
						t.Errorf("shape %s %.1f %s %d %v %v", m, rad, shape, size, sample(30), sample(43))
					}
					for j := -7; j <= 7; j++ {
						for k := -7; k <= 7; k++ {
							if img.RGBAAt(size/2+j, size/2+k).A != 0 {
								t.Fatal("player obscured")
							}
						}
					}
				}
			}
		}
	}
}
func TestUncertainModesDoNotPaint(t *testing.T) {
	for _, mode := range []string{"MAP", "LOCK", "RECHECK", "NO_ROUTE", "HUB", "HIDE", "STILL", ""} {
		for _, b := range glyph(Decision{Mode: mode, Aim: Pt{40, 0}, Shape: solid}, 138).Pix {
			if b != 0 {
				t.Fatal(mode)
			}
		}
	}
}
func rectangle(p *crop, x, y, w, h int, c rgb) {
	for j := y; j < y+h; j++ {
		for i := x; i < x+w; i++ {
			p[i+j*width] = c
		}
	}
}
func TestDoorGroupingAndNoLandmark(t *testing.T) {
	var s Navigator
	s.reset()
	for i := 0; i < 2; i++ {
		s.p = Pt{float64(9 * i), 0}
		s.history = append(s.history, s.p)
		p := new(crop)
		rectangle(p, 212-9*i, 82, 16, 4, rgb{221, 159, 62})
		rectangle(p, 211-9*i, 92, 20, 8, rgb{221, 159, 62})
		s.markers(inspect(p), i+1)
		if len(s.pins) != 1 || s.pins[0].seen != i+1 {
			t.Fatal(s.pins)
		}
		if len(s.doors(i+1)) != i {
			t.Fatal("premature confirmation")
		}
	}
	if s.pins[0].kind != "door" {
		t.Fatal(s.pins)
	}
	g := new(field)
	for i := range g.step {
		g.step[i] = 1
		g.dist[i] = 1
	}
	if k, _, _ := s.landmark(g, s.p, 3); k != 0 {
		t.Fatal("door was a destination")
	}
}
func TestTransitionIsNotDoor(t *testing.T) {
	var s Navigator
	s.reset()
	p := new(crop)
	rectangle(p, 83, 50, 8, 10, rgb{241, 137, 55})
	rectangle(p, 102, 2, 8, 10, rgb{241, 137, 55})
	rectangle(p, 178, 132, 5, 6, rgb{240, 155, 50})
	s.markers(inspect(p), 4)
	if len(s.pins) != 1 || s.pins[0].kind != "transition" || !s.pins[0].reached {
		t.Fatal(s.pins)
	}
}
func TestCrossingNeedsLinkedOppositeSides(t *testing.T) {
	for _, v := range []struct {
		p          Pt
		link, want bool
	}{{Pt{30, 0}, true, true}, {Pt{-30, 0}, true, false}, {Pt{30, 0}, false, false}, {Pt{0, 2}, true, false}, {Pt{30, 68}, true, false}} {
		if crossing(Pt{}, []stepSample{{1, Pt{-28, 0}, false}, {2, v.p, v.link}}) != v.want {
			t.Fatal(v)
		}
	}
}
func TestPassageConnectsOnlyItsTwoMouths(t *testing.T) {
	for _, sign := range []int{-1, 1} {
		for _, confirmed := range []bool{true, false} {
			var n Navigator
			n.reset()
			for y := -15; y <= 15; y++ {
				for x := -28; x <= 28; x++ {
					c := cell{Time: 10, Near: 1}
					if abs(x-8*sign) <= 2 {
						c.Wall = 6
						c.Clutter = 12
					}
					n.cells[Tile{x, y}] = c
				}
			}
			n.pins = []pin{{kind: "door", pos: Pt{float64(32 * sign), 0}, seen: 1, last: 10, baseline: 20}}
			if confirmed {
				n.pins[0].seen = 3
				n.pins[0].reached = true
				n.pins[0].crossed = true
			}
			g := n.plan(10)
			if (g.dist[origin+17*sign] < infinity) != confirmed {
				t.Fatal("unavailable crossing or false shortcut", sign, confirmed, g.passages)
			}
			if g.step[origin+8*sign] != 0 || g.step[origin+8*sign+side*6] != 0 {
				t.Fatal("wall was carved")
			}
			if confirmed {
				p := g.passages[0]
				if x, ok := g.connector(p.b, p.a); !ok || x.id != 1 {
					t.Fatal("not bidirectional")
				}
			}
		}
	}
}
func TestNoConnectionIntoUnknown(t *testing.T) {
	var s Navigator
	s.reset()
	for y := -12; y < 13; y++ {
		for x := -10; x < 6; x++ {
			s.cells[Tile{x, y}] = cell{Time: 3, Near: 1}
		}
	}
	s.pins = []pin{{kind: "door", pos: Pt{41, 0}, last: 3, seen: 5, baseline: 15}}
	if len(s.plan(3).passages) != 0 {
		t.Fatal("invented a passage")
	}
}
func TestResetDropsHistoryAndHighlights(t *testing.T) {
	s := Navigator{p: Pt{100, 150}, trail: []stepSample{{}}, anchors: []keyframe{{}}, pins: []pin{{}}, history: []Pt{{}}, fragments: []edgeSample{{}}, branches: []branch{{}}}
	s.reset()
	if len(s.anchors)+len(s.history)+len(s.trail)+len(s.branches)+len(s.fragments)+len(s.pins) != 0 || s.p != (Pt{}) {
		t.Fatal("history retained")
	}
}
func TestDifferentDoorsStaySeparate(t *testing.T) {
	var n Navigator
	n.reset()
	for j := 0; j < 2; j++ {
		n.p = Pt{float64(j * 10), 0}
		buf := new(crop)
		rectangle(buf, 104-j*10, 50, 7, 10, rgb{224, 161, 58})
		rectangle(buf, 132-j*10, 50, 7, 10, rgb{224, 161, 58})
		n.markers(inspect(buf), j+1)
	}
	if len(n.doors(2)) != 2 {
		t.Fatal(n.pins)
	}
}
func TestMapAndLongReacquisition(t *testing.T) {
	var s Navigator
	feed := func(i, x int) Decision {
		f := shifted(-x, 0)
		f.Mark = 20
		return s.step(i, f)
	}
	for i := 1; i <= 4; i++ {
		feed(i, i*4)
	}
	initial := s.segment
	for i := 5; i <= 65; i++ {
		if d := s.step(i, &Image{Label: 1200, AreaText: true}); d.Mode != "MAP" || d.Paintable() {
			t.Fatal(d)
		}
	}
	after := feed(66, 25)
	if after.Relock == 0 || s.segment != initial || math.Abs(s.p.X-21) > 1 {
		t.Fatal(after)
	}
	// A loading screen and lack of spatial evidence invalidate the chain.
	s.step(67, &Image{})
	f := inspect(&crop{})
	f.Mark = 20
	if d := s.step(68, f); d.Mode != "LOCK" || d.Segment == initial || d.Paintable() {
		t.Fatal(d)
	}
}
func TestNoShapeNoGlyph(t *testing.T) {
	for _, shape := range []string{"", hidden, "bad"} {
		d := Decision{Mode: "EXPLORE", Shape: shape, Aim: Pt{38, 0}}
		if d.Paintable() {
			t.Fatal(shape)
		}
		for _, b := range glyph(d, 138).Pix {
			if b != 0 {
				t.Fatal("unlabelled ink")
			}
		}
	}
}
func TestSingleAnchorCannotRelock(t *testing.T) {
	n := Navigator{when: 5, anchors: []keyframe{{1, Pt{}, shifted(0, 0).spectrumOf()}}}
	if _, _, ok := n.relock(shifted(-14, 0), 6); ok {
		t.Fatal("accepted a single correlation")
	}
}
func TestShortEdgeRequiresMotionAndCurrentPixels(t *testing.T) {
	p := Pt{75, 0}
	n := Navigator{fragments: []edgeSample{{1, Pt{1, 0}, p}, {2, Pt{}, p}}}
	if n.corroborated(2, p) {
		t.Fatal("stationary duplicate")
	}
	n.fragments[0].pose = Pt{-20, 0}
	if !n.corroborated(2, p) || n.corroborated(3, p) {
		t.Fatal("current evidence required")
	}
}

func TestMinimapIsolationAndOrientation(t *testing.T) {
	input := make([]byte, 1920*1080*4)
	other := make([]byte, len(input))
	for i := range other {
		other[i] = 255
	}
	var want crop
	for y := 0; y < 270; y++ {
		for x := 0; x < 360; x++ {
			j := ((1079-6-y)*1920 + 1550 + x) * 4
			color := rgb{byte(x*7 + y), byte(y * 13), byte(x * 11)}
			want[y*360+x] = color
			for _, p := range [][]byte{input, other} {
				p[j], p[j+1], p[j+2] = color.b, color.g, color.r
			}
		}
	}
	for _, p := range [][]byte{input, other} {
		got, err := minimapCrop(p)
		if err != nil || *got != want {
			t.Fatal("pixels outside the minimap, padding, or row order affected the observation", err)
		}
	}
}

func TestInvalidEvidenceFrameRejected(t *testing.T) {
	input := make([]byte, 1920*1080*4+1)
	for _, n := range []int{0, 1, len(input) - 2, len(input)} {
		if got, err := minimapCrop(input[:n]); got != nil || err == nil {
			t.Fatal("accepted malformed frame", n)
		}
	}
}
