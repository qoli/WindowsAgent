package main

import "testing"

func TestRemoteReacquisitionNeedsAnUnbrokenMapAndDistinctViews(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		before, elapsed, separation int
		full, want                  bool
	}{
		{"verified displacement", 310, 17, 30, true, true},
		{"off map", 310, 17, 30, false, false},
		{"too far", 415, 17, 30, true, false},
		{"same view", 310, 17, 0, true, false},
		{"two close views", 310, 17, 6, true, false},
		{"one second", 310, 2, 30, true, false},
		{"expired", 310, 121, 30, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			last := 20
			n := Navigator{when: last, p: Pt{float64(-tc.before), 0}}
			if tc.full {
				n.mapStart = last + 1
				n.lastMap = last + tc.elapsed - 1
			}
			n.anchors = []keyframe{
				{12, Pt{0, 0}, shifted(0, 0).spectrumOf()},
				{16, Pt{float64(tc.separation), 0}, shifted(-tc.separation, 0).spectrumOf()},
			}
			p, _, ok := n.relock(shifted(0, 0), last+tc.elapsed)
			if ok != tc.want || (ok && p.Norm() > 1) {
				t.Fatal("recovery", ok, p)
			}
		})
	}
}
