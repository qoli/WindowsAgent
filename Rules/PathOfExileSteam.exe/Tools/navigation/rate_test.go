//go:build !windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"math/rand"
	"testing"
)

type observation struct {
	pos       Pt
	cur, prev int
	decision  bool
	rest      bool
	mask      bool
}

func (m *labWorld) stream(condition string) []observation {
	path := m.reference()
	path = path[:min(len(path), 43)]
	last := path[0]
	frames := []observation{{pos: m.at[last], cur: last, prev: -1, decision: true}}
	r := rand.New(rand.NewSource(int64(m.seed * 1167)))
	for i := 1; i < len(path); i++ {
		dst := path[i]
		count := 3
		if condition != "constant" {
			count = 2 + r.Intn(4)
		}
		a, b := m.at[last], m.at[dst]
		for j := 1; j <= count; j++ {
			p := a.Add(b.Sub(a).Scale(float64(j) / float64(count)))
			x := observation{pos: p, decision: j == count && i < len(path)-1, cur: dst, prev: last}
			frames = append(frames, x)
			if j == count/2 && condition != "constant" && r.Intn(4) == 0 {
				x.rest = true
				waited := 1 + r.Intn(6)
				for k := 0; k < waited; k++ {
					frames = append(frames, x)
				}
			}
		}
		last = dst
	}
	if condition == "occluded" {
		for i := 5 + r.Intn(19); i < len(frames); i += 19 + r.Intn(22) {
			length := 1 + r.Intn(3)
			for j := i; j < i+length && j < len(frames); j++ {
				frames[j].mask = true
			}
		}
	}
	return frames
}

type stressStat struct {
	PosePairs, BadPose                                                                                                                           int
	Frames, Stops, HiddenInput, Stale, Resets, Regain, Opportunities, Blocked, New, Old, Miss, Silent, Strong, StrongNew, Weak, WeakNew, Reverse int
	Digest                                                                                                                                       string
}

func (m *labWorld) calculateStress(name string) stressStat {
	seq := m.stream(name)
	clear(m.explored)
	var nav Navigator
	seen := map[int]bool{}
	s := stressStat{Frames: len(seq)}
	digest := sha256.New()
	var old, lastVisible Decision
	var lastPose Pt
	for j, x := range seq {
		tick := 1000 + j
		f := m.frame(x.pos, tick)
		if x.rest {
			s.Stops++
		}
		if x.mask {
			s.HiddenInput++
			f = new(crop)
		}
		var buf [width * height * 3]byte
		for i, v := range f {
			buf[i*3], buf[i*3+1], buf[i*3+2] = v.r, v.g, v.b
		}
		digest.Write(buf[:])
		img := inspect(f)
		next := nav.step(tick, img)
		if img.visible() {
			// Compare even across a temporarily hidden map. A reset appears
			// separately, never as a correct or an incorrect displacement.
			pose := Pt{math.Round(x.pos.X), math.Round(x.pos.Y)}
			if lastVisible.T > 0 && lastVisible.Segment == next.Segment {
				s.PosePairs++
				if next.P.Sub(lastVisible.P).Sub(pose.Sub(lastPose)).Norm() > 2.5 {
					s.BadPose++
				}
			}
			lastVisible, lastPose = next, pose
		}
		if j > 0 && next.Mode == "LOCK" {
			s.Resets++
		}
		if next.Relock != 0 {
			s.Regain++
		}
		if next.Paintable() && x.mask {
			s.Stale++
		}
		if next.Paintable() && old.Paintable() && next.Aim.Unit().Dot(old.Aim.Unit()) < -.5 {
			s.Reverse++
		}
		old = next
		if !x.decision {
			continue
		}
		seen[x.cur] = true
		m0 := m.measure(x.cur, x.prev, tick, next, seen)
		if m0.New == 0 {
			continue
		}
		s.Opportunities++
		if x.mask {
			s.Blocked++
		}
		if next.Shape == solid {
			s.Strong++
			if m0.Fresh {
				s.StrongNew++
			}
		}
		if next.Shape == hollow {
			s.Weak++
			if m0.Fresh {
				s.WeakNew++
			}
		}
		switch {
		case m0.Skip:
			s.Silent++
		case !m0.Legal:
			s.Miss++
		case m0.Fresh:
			s.New++
		default:
			s.Old++
		}
	}
	s.Digest = hex.EncodeToString(digest.Sum(nil))
	return s
}

func TestFrameRateStress(t *testing.T) {
	dir := mazeOutput(t, "97000")
	for _, family := range mazeFamilies {
		for seed := 97000; seed <= 97007; seed++ {
			t.Run(fmt.Sprintf("%s_%d", family, seed), func(t *testing.T) {
				t.Parallel()
				m := makeMaze(family, seed)
				out := map[string]stressStat{}
				for _, k := range []string{"constant", "variable", "occluded"} {
					a := m.calculateStress(k)
					out[k] = a
					if a.Stale > 0 || a.Opportunities != a.Old+a.Miss+a.New+a.Silent || a.Strong+a.Weak+a.Silent != a.Opportunities {
						t.Fatalf("inconsistent tally: %+v", a)
					}
				}
				if out["constant"].Opportunities != out["variable"].Opportunities || out["variable"].Opportunities != out["occluded"].Opportunities || out["variable"].Frames != out["occluded"].Frames {
					t.Fatal("different trajectory")
				}
				writeCase(t, dir, family, seed, out)
			})
		}
	}
}
