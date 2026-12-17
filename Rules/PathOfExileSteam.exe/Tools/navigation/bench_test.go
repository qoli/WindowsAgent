//go:build !windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

type moment struct {
	T, At, Previous, Choice, New, Options  int
	Mode, Shape, Why                       string
	Angle, Error                           float64
	Fresh, Legal, Gate, Across, Back, Skip bool
}
type walk struct {
	Steps, Visited, Repeat, Back, Unnecessary, Used, Frames, Lost, DoorViews, Linked, Crossed, DoorGoals int
	Path                                                                                                 []int
	Decisions                                                                                            []moment
	ImageSHA256                                                                                          string
}
type caseResult struct {
	Family                                                           string
	Seed, Rotation, Pitch, Width, Reveal, Nodes, Edges, Doors, Start int
	Fixed, Guided, Plain                                             walk
}

func (m *labWorld) measure(cur, prev, tick int, d Decision, seen map[int]bool) moment {
	v := moment{T: tick, At: cur, Previous: prev, Options: len(m.adj[cur]), Mode: d.Mode, Shape: d.Shape, Why: d.Basis, Angle: d.Angle, Choice: -1, Error: 180}
	for _, to := range m.adj[cur] {
		if !seen[to] {
			v.New++
		}
		if !d.Paintable() {
			continue
		}
		heading := m.at[to].Sub(m.at[cur]).angle()
		diff := math.Abs(math.Mod(540+d.Angle-heading, 360) - 180)
		if diff < v.Error {
			v.Error = diff
			v.Choice = to
		}
	}
	if v.Choice >= 0 && v.Error <= 45 {
		v.Legal = true
		v.Fresh = !seen[v.Choice]
		v.Gate = m.doors[pairID(cur, v.Choice)]
		v.Back = v.Choice == prev
	}
	v.Across = d.Through != 0
	v.Skip = !d.Paintable()
	return v
}

// Sensor-independent DFS, never influenced by an arrow.
func (m *labWorld) reference() []int {
	r := rand.New(rand.NewSource(int64(m.seed + 52534)))
	visited := make(map[int]bool)
	var path []int
	var dfs func(int)
	dfs = func(a int) {
		visited[a] = true
		path = append(path, a)
		for _, i := range r.Perm(len(m.adj[a])) {
			b := m.adj[a][i]
			if visited[b] {
				continue
			}
			dfs(b)
			if len(visited) == len(m.adj) {
				return
			}
			path = append(path, a)
		}
	}
	dfs(m.start)
	if len(visited) != len(m.at) {
		panic("bad DFS")
	}
	return path
}

// Local walker knows only the incoming direction, immediate neighbours
// and traversal counts. Prefer not to U-turn, then least used, then straight.
// It never receives a list of unexplored nodes or a shortest path.
func (m *labWorld) local(cur, prev int, counts map[edgeID]int) int {
	heading := Pt{1, 0}
	if prev >= 0 {
		heading = m.at[cur].Sub(m.at[prev]).Unit()
	}
	best, next := math.Inf(1), -1
	for _, b := range m.adj[cur] {
		cost := 3*float64(counts[pairID(cur, b)]) - heading.Dot(m.at[b].Sub(m.at[cur]).Unit())
		if b == prev {
			cost += 1000
		}
		if cost < best {
			best, next = cost, b
		}
	}
	return next
}

func (m *labWorld) walk(mode string) walk {
	return m.walkAtSpeed(mode, false)
}

func (m *labWorld) walkAtSpeed(mode string, variable bool) walk {
	clear(m.explored)
	var nav Navigator
	var out walk
	var d Decision
	last := -1
	cur := m.start
	seen := map[int]bool{cur: true}
	counts := make(map[edgeID]int)
	out.Path = []int{cur}
	plan := m.reference()
	digest := sha256.New()
	tick := 1000
	cadence := rand.New(rand.NewSource(int64(10109 + m.seed*2143)))
	feed := func(p Pt) {
		if mode == "plain" {
			return
		}
		frame := m.frame(p, tick)
		if mode == "fixed" {
			var raw [width * height * 3]byte
			for i, v := range frame {
				raw[3*i], raw[3*i+1], raw[3*i+2] = v.r, v.g, v.b
			}
			digest.Write(raw[:])
		}
		d = nav.step(tick, inspect(frame))
		if d.Mode == "LOCK" && tick != 1000 {
			out.Lost++
		}
		if d.Goal == "door" {
			out.DoorGoals++
		}
		for _, door := range d.Doors {
			if door.OnMap {
				out.DoorViews++
				if door.Connected {
					out.Linked++
				}
			}
		}
		if d.Through != 0 {
			out.Crossed++
		}
		out.Frames++
		tick++
	}
	feed(m.at[cur])
	for len(seen) < len(m.at) {
		if mode == "fixed" && (out.Frames+3 > 150 || out.Steps+1 >= len(plan)) {
			break
		}
		if mode != "fixed" && out.Steps >= 48 {
			break
		}
		pick := m.measure(cur, last, tick-1, d, seen)
		if mode != "plain" {
			out.Decisions = append(out.Decisions, pick)
		}
		next := -1
		if mode == "fixed" {
			next = plan[out.Steps+1]
		} else if mode == "guided" && pick.Legal {
			next = pick.Choice
			out.Used++
		} else {
			next = m.local(cur, last, counts)
		}
		legal := false
		for _, q := range m.adj[cur] {
			if q == next {
				legal = true
			}
		}
		if !legal {
			panic("move outside abstract graph")
		}
		if next == last {
			out.Back++
			if pick.New > 0 {
				out.Unnecessary++
			}
		}
		e := pairID(cur, next)
		if counts[e] > 0 {
			out.Repeat++
		}
		counts[e]++
		from, to := m.at[cur], m.at[next]
		ticks, pause := 3, 0
		if variable {
			// The same cadence is used at the same step in either arm.
			ticks = 2 + cadence.Intn(4)
			if cadence.Intn(5) == 0 {
				pause = 1 + cadence.Intn(5)
			}
		}
		for j := 1; j <= ticks; j++ {
			pos := from.Add(to.Sub(from).Scale(float64(j) / float64(ticks)))
			feed(pos)
			if j == ticks/2 {
				for k := 0; k < pause; k++ {
					feed(pos)
				}
			}
		}
		out.Steps++
		last, cur = cur, next
		seen[cur] = true
		out.Path = append(out.Path, cur)
	}
	if mode == "fixed" {
		out.ImageSHA256 = hex.EncodeToString(digest.Sum(nil))
	}
	out.Visited = len(seen)
	return out
}

var mazeFamilies = []string{"tree", "loop", "choke", "door", "ring", "comb", "rooms", "irregular"}

// The two large simulation batches are opt-in. Each run writes only synthetic
// measurements to a new subdirectory, never into a prior experiment.
func mazeOutput(t *testing.T, name string) string {
	t.Helper()
	base := os.Getenv("POE2_NAV_BENCH_DIR")
	if base == "" {
		t.Skip("set POE2_NAV_BENCH_DIR for the full simulation")
	}
	if !filepath.IsAbs(base) {
		t.Fatal("POE2_NAV_BENCH_DIR must be absolute")
	}
	dir := filepath.Join(base, name)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeCase(t *testing.T, dir, family string, seed int, data any) {
	t.Helper()
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%d.json", family, seed)), b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestAbstractMaze(t *testing.T) {
	dir := mazeOutput(t, "91000")
	for _, family := range mazeFamilies {
		for seed := 91000; seed <= 91015; seed++ {
			t.Run(fmt.Sprintf("%s_%d", family, seed), func(t *testing.T) {
				t.Parallel()
				m := makeMaze(family, seed)
				out := caseResult{Family: family, Seed: seed, Nodes: len(m.at), Doors: len(m.doors), Start: m.start, Pitch: m.pitch, Width: m.widthPx, Rotation: m.rotation, Reveal: m.fog}
				for _, list := range m.adj {
					out.Edges += len(list)
				}
				out.Edges /= 2
				out.Fixed = m.walk("fixed")
				out.Guided = m.walk("guided")
				out.Plain = m.walk("plain")
				if out.Fixed.Frames > 150 || out.Guided.Steps > 48 || out.Plain.Steps > 48 || family == "tree" && out.Edges+1 != out.Nodes {
					t.Fatal("bad graph or budget")
				}
				if out.Fixed.DoorGoals != 0 || out.Guided.DoorGoals != 0 {
					t.Fatal("passage treated as a destination")
				}
				writeCase(t, dir, family, seed, out)
			})
		}
	}
}
