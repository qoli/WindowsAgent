package main

import "testing"

func TestFaintFragmentsNeedTwoMovingViewsAndLightCover(t *testing.T) {
	for _, tc := range []struct {
		name               string
		dx, world, elapsed int
		rock, want         bool
	}{
		{"aligned", 20, 0, 1, true, true},
		{"stationary", 0, 0, 1, true, false},
		{"fixed to screen", 20, 20, 1, true, false},
		{"different object", 20, 9, 1, true, false},
		{"dropped frame", 20, 0, 2, true, false},
		{"no surrounding roof", 20, 0, 1, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s Navigator
			feed := func(tick, x, delta int) {
				f := new(crop)
				u := cx + 75 - x + delta
				if tc.rock {
					rectangle(f, u-18, cy-18, 38, 38, rgb{177, 157, 167})
				}
				rectangle(f, u, cy-2, 2, 4, rgb{188, 144, 79})
				s.p = Pt{float64(x), 0}
				s.occlusions(inspect(f), tick)
			}
			feed(1, 0, 0)
			if len(s.hints) > 0 {
				t.Fatal("one frame accepted")
			}
			feed(1+tc.elapsed, tc.dx, tc.world)
			if (len(s.hints) > 0) != tc.want {
				t.Fatal("incorrect temporal match", s.hints)
			}
			s.reset()
			if len(s.hints)+len(s.slivers) != 0 {
				t.Fatal("scene reset retained yellow fragments")
			}
		})
	}
}

func TestFaintApproachNeverOpensWall(t *testing.T) {
	for _, tc := range []struct {
		name                               string
		wall                               int
		visited, competing, relocked, want bool
	}{
		{"near side only", 18, false, false, false, true},
		{"unreachable", 6, false, false, false, false},
		{"already inspected", 18, true, false, false, false},
		{"conflicting targets", 18, false, true, false, false},
		{"uncertain location", 18, false, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s Navigator
			s.reset()
			s.hints = []Pt{{88, 0}}
			if tc.visited {
				s.history = []Pt{{64, 0}}
			}
			if tc.competing {
				s.hints = append(s.hints, Pt{-81, 0})
			}
			for x := -12; x <= 35; x++ {
				for y := -8; y <= 8; y++ {
					c := cell{Time: 10, Near: 10}
					if x == tc.wall {
						c.Wall = 7
					}
					s.cells[Tile{x, y}] = c
				}
			}
			g := s.plan(10)
			d := Decision{R: registration{Peak: .4, Ratio: 6}}
			if tc.relocked {
				d.Relock = 9
			}
			if ok := s.approachOcclusion(10, g, &d); ok != tc.want {
				t.Fatal(ok, d.Target)
			}
			if !tc.want {
				return
			}
			s.finish(10, &d, "EXPLORE")
			if d.Shape != hollow || d.Basis != "OCCLUSION" || d.Target.X >= float64(tc.wall*grid) || d.Target == d.Marker || len(g.passages) > 0 || len(s.pins) > 0 || len(d.Path) == 0 || g.dist[origin+25] != infinity {
				t.Fatal("faint clue became a through-route", d)
			}
			for _, p := range d.Path {
				if p.X >= float64(tc.wall*grid) {
					t.Fatal("crossed wall", p)
				}
			}
		})
	}
}
