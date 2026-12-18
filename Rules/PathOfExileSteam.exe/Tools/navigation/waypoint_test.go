package main

import (
	"testing"
	"time"
)

// Synthetic shapes only. The test uses neither recorded pixels nor zone names.
func paintRing(c *crop, x, y int) {
	for j := -4; j <= 4; j++ {
		for i := -7; i <= 7; i++ {
			ellipse := i*i*16 + j*j*49
			if ellipse >= 450 && ellipse < 1040 || j >= -2 && j <= 1 && abs(i) <= j+3 {
				c[x+i+(y+j)*width] = rgb{183, 211, 250}
			}
		}
	}
}

func TestWaypointGlyph(t *testing.T) {
	c := new(crop)
	for y := 60; y <= 76; y++ {
		for x := 20; x <= 32; x++ {
			if abs(x-26) <= 1 || y >= 71 { // blue checkpoint
				c[y*width+x] = rgb{74, 190, 248}
			}
		}
		for x := 102; x <= 119; x++ { // solid blue decoration
			c[y*width+x] = rgb{176, 213, 250}
		}
	}
	if _, ok := waypointGlyph(inspect(c)); ok {
		t.Fatal("decoration or checkpoint was used as a waypoint")
	}
	paintRing(c, 226, 145)
	pt, ok := waypointGlyph(inspect(c))
	if !ok || pt.Sub(Pt{46, 10}).Norm() > 1.5 {
		t.Fatal("missed centred ring", pt, ok)
	}
	paintRing(c, 140, 221)
	if _, ok := waypointGlyph(inspect(c)); ok {
		t.Fatal("two different rings in one sample")
	}
}

func TestWaypointRequiresAgreementInWorld(t *testing.T) {
	var a atlas
	for i, x := range []int{224, 224, 215, 202, 190} {
		c := new(crop)
		paintRing(c, x, 150)
		player := Pt{float64(224 - x), 0}
		if i == 0 {
			player.X = -40
		}
		tick := []int{1, 2, 4, 5, 6}[i]
		a.markWaypoint(inspect(c), player, tick)
		if a.nearWaypoint(Pt{44, 15}) != (i == 4) {
			t.Fatal("confirmation at", i, a.waypoints)
		}
	}
}

func TestAtlasWaypointReset(t *testing.T) {
	c := shifted(0, 0).pixels
	for x := cx - 4; x <= cx+4; x++ {
		c[cy*width+x] = rgb{255, 149, 10}
	}
	paintRing(c, 224, 150)
	var a atlas
	for i, sec := range []int64{0, 1, 2, 6} {
		f, err := a.sample(time.Unix(100+sec, 0), c)
		if err != nil || (len(f.Waypoints) == 1) != (i == 2) {
			t.Fatal(i, err, f.Waypoints)
		}
	}
}
