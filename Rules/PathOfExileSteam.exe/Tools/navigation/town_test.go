package main

import "testing"

func TestDistrictRejectsTransientHighlights(t *testing.T) {
	p := []Pt{{-90, -60}, {-20, 11}, {40, -30}, {83, 54}}
	var n Navigator
	n.reset()
	n.district(1, 30000, p)
	if n.hub >= 1 {
		t.Fatal("single sample")
	}
	n.district(2, 30000, []Pt{{-85, -63}, {-35, 18}, {63, -30}, {70, 80}})
	if n.hub >= 2 {
		t.Fatal("unstable symbols")
	}
	n.district(3, 30000, p)
	n.district(4, 32000, []Pt{{-88, -60}, {-20, 9}, {42, -30}, {85, 56}})
	if n.hub < 4 || n.hub > 7 {
		t.Fatal(n.hub)
	}
	for i := 5; i < 9; i++ {
		n.district(i, 35000, []Pt{{0, 0}, {30, 0}, {10, 10}, {18, 18}})
	}
	if n.hub >= 8 {
		t.Fatal("stale town suppression")
	}
	n.reset()
	n.district(9, 30000, p)
	n.district(10, 100, p)
	if n.hub >= 9 || len(n.districtView.points) != 0 {
		t.Fatal("reset or low support")
	}
}
func TestAreaTextRejectsAnOrangeFlash(t *testing.T) {
	p := new(crop)
	orange := rgb{212, 146, 44}
	rectangle(p, 226, 6, 126, 100, orange)
	if inspect(p).AreaText {
		t.Fatal("solid orange classified as map")
	}
	p = new(crop)
	for _, y := range []int{10, 37, 67, 94} {
		rectangle(p, 267, y, 68, 10, orange)
	}
	if !inspect(p).AreaText {
		t.Fatal("missing spaced area text")
	}
}
