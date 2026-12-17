package main

import (
	"image/color"
	"math"
	"math/rand"
	"testing"
)

func shifted(dx, dy int) *Image {
	p := new(crop)
	r := rand.New(rand.NewSource(42))
	for k := 0; k < 2300; k++ {
		x := r.Intn(200) + 70 + dx
		y := r.Intn(166) + 50 + dy
		if x > 3 && x < width-3 && y > 3 && y < height-3 {
			p[y*width+x] = rgb{124, 94, 145}
		}
	}
	return inspect(p)
}
func TestCorrelation(t *testing.T) {
	a, b := shifted(0, 0), shifted(34, -18)
	if r := displacement(a, b); !r.good() || r.Delta.Sub(Pt{-34, 18}).Norm() > 1 {
		t.Fatal(r)
	}
	if displacement(a, inspect(new(crop))).good() {
		t.Fatal("flat sample accepted")
	}
}
func TestNoClues(t *testing.T) {
	var s Navigator
	for i := 0; i < 3; i++ {
		f := shifted(i, 0)
		f.Mark = 22
		if s.step(i, f).Show() {
			t.Fatal("empty map")
		}
	}
	if s.step(3, inspect(&crop{})).Show() {
		t.Fatal("hidden HUD")
	}
}
func TestArrow(t *testing.T) {
	for _, mode := range []string{"HIDE", "MAP", "LOCK", "NO_ROUTE", "RECHECK", "STILL", "RETURN", "EXPLORE", "LANDMARK"} {
		for _, deg := range []float64{0, 45, 90, 130, 180, 225, 270, 315} {
			x, y := math.Cos(deg*math.Pi/180), math.Sin(deg*math.Pi/180)
			d := Decision{Mode: mode, Shape: solid, Aim: Pt{x * 34, y * 34}}
			a := glyph(d, 138)
			ink := 0
			for i := 0; i < len(a.Pix); i += 4 {
				if a.Pix[i+3] > 0 {
					ink++
				}
			}
			if a.RGBAAt(69, 69) != (color.RGBA{}) || (ink > 150) != d.Show() {
				t.Fatal(mode, ink)
			}
			if d.Show() && a.RGBAAt(69+round(x*38), 69+round(y*38)).A < 100 {
				t.Fatal("direction", deg)
			}
		}
	}
}
