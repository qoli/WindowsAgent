package main

import (
	"math/rand"
	"testing"
)

// Generate two partial views of one larger scene. No periodic wrap, no game data.
func sceneView(seed int64, offset Pt) *Image {
	buf := new(crop)
	r := rand.New(rand.NewSource(seed))
	for j := 0; j < 30000; j++ {
		x := r.Intn(980) - 310 - round(offset.X)
		y := r.Intn(740) - 235 - round(offset.Y)
		c := uint8(r.Intn(160) + 70)
		if x < 0 || y < 0 || x >= width || y >= height {
			continue
		}
		buf[y*width+x] = rgb{c, c, c}
	}
	img := inspect(buf)
	img.Mark = 22
	return img
}

func TestMapShiftRejectsPhaseWrap(t *testing.T) {
	for _, shift := range []Pt{{-158, -23}, {158, 23}, {-214, 96}, {124, -92}, {-9, -94}, {3, 0}, {0, -157}, {0, 158}} {
		a, b := sceneView(518, Pt{}), sceneView(518, shift)
		old := displacement(a, b)
		if shift.X == -158 && (!old.good() || old.Delta.X <= 0) {
			t.Fatal("test must exercise an accepted alias", old)
		}
		got, ok := afterMap(a, b, old, 6)
		if !ok || got.Delta.Sub(shift).Norm() > 1 {
			t.Fatalf("shift %v, old %v, got %v (%v)", shift, old, got, ok)
		}
	}
}
func TestMapShiftRequiresNonWrappingTexture(t *testing.T) {
	a := sceneView(901, Pt{})
	for _, other := range []*Image{sceneView(902, Pt{}), inspect(new(crop)), sceneView(901, Pt{333, 0})} {
		if _, ok := afterMap(a, other, registration{Peak: 1, Ratio: 10}, 8); ok {
			t.Fatal("accepted unverifiable geometry")
		}
	}
	for _, dt := range []int{0, 1, 2, 56, 200} {
		b := sceneView(901, Pt{158, 23})
		if _, ok := afterMap(a, b, displacement(a, b), dt); ok {
			t.Fatalf("impossible or unbounded jump for %d s", dt)
		}
	}
}
func TestMapPositionDoesNotInventPath(t *testing.T) {
	var s Navigator
	s.step(100, sceneView(518, Pt{}))
	first := s.segment
	for tick := 101; tick <= 102; tick++ {
		if d := s.step(tick, &Image{AreaText: true}); d.Mode != "MAP" || d.Paintable() {
			t.Fatal(d)
		}
	}
	d := s.step(103, sceneView(518, Pt{-158, -23}))
	if d.Segment != first || d.Relock != 100 || d.Shape == solid || d.P.Sub(Pt{-158, -23}).Norm() > 1 || s.trail[len(s.trail)-1].linked {
		t.Fatal("pose or link", d)
	}
	if s.cells[tile(Pt{-79, -12})].Pass != 0 {
		t.Fatal("drew a shortcut through unobserved ground")
	}
}

func TestConflictingHistoricalPoseDoesNotMergeRooms(t *testing.T) {
	weak := registration{Delta: Pt{}, Peak: .31, Ratio: 1.8}
	if !conflicts(weak, Pt{}) {
		t.Fatal("ambiguous repeated room accepted as no motion")
	}
	direct := registration{Delta: Pt{97, -4}, Peak: .25, Ratio: 2.1}
	if !conflicts(direct, Pt{-109, 0}) || conflicts(direct, Pt{96, -4}) {
		t.Fatal("historical agreement check")
	}
}

func TestNewInstanceDiscardsTargetsAndTravel(t *testing.T) {
	var s Navigator
	s.step(200, sceneView(118, Pt{}))
	second := s.step(201, sceneView(118, Pt{24, 0}))
	if !second.Linked {
		t.Fatal("known short step should be linked")
	}
	s.todo.items = []junction{{id: 1, target: Pt{200, 80}}}
	s.branches = []branch{{target: Pt{190, 90}}}
	s.step(202, &Image{})
	next := s.step(203, sceneView(551, Pt{}))
	if next.Segment == second.Segment || next.Mode != "LOCK" || next.Linked || next.Paintable() ||
		len(s.trail) != 1 || len(s.todo.items) > 0 || len(s.branches) > 0 {
		t.Fatal("unrelated imagery kept old targets", next)
	}
}

func TestRecoveredPoseNeverCountsAsMeasuredStep(t *testing.T) {
	var s Navigator
	s.trail = []stepSample{{t: 96}}
	d := Decision{Relock: 91, R: registration{Delta: Pt{35, 0}, Peak: .4, Ratio: 6}}
	if s.addStep(97, d) || s.trail[1].linked {
		t.Fatal("relock established an unobserved link")
	}
}
