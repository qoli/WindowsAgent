package realtime

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

type boardFrame struct {
	File, SHA, Expected string
	Sequence            uint64
	Misses              int
	pixels              []byte
}
type boardCase struct {
	Board  BoardSpec
	Frames []boardFrame
}

func replayCase(t *testing.T) boardCase {
	t.Helper()
	root := os.Getenv("GRID_CASE")
	if root == "" {
		t.Skip("private grid replay not requested")
	}
	data, err := os.ReadFile(filepath.Join(root, "case.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c boardCase
	if err = json.Unmarshal(data, &c); err != nil || len(c.Frames) < 2 || !c.Board.valid() {
		t.Fatal("invalid case", err)
	}
	for i := range c.Frames {
		f := &c.Frames[i]
		data, err = os.ReadFile(f.File)
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != f.SHA {
			t.Fatal("PNG integrity", i)
		}
		im, err := png.Decode(bytes.NewReader(data))
		w, h := c.Board.Width, c.Board.Height
		if err != nil || im.Bounds() != image.Rect(0, 0, w, h) || len(f.Expected) != c.Board.Rows*c.Board.Columns {
			t.Fatal("geometry", i)
		}
		f.pixels = make([]byte, 4*w*h)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				r, g, b, _ := im.At(x, y).RGBA()
				j := 4 * ((h-1-y)*w + x)
				f.pixels[j], f.pixels[j+1], f.pixels[j+2], f.pixels[j+3] = byte(b>>8), byte(g>>8), byte(r>>8), 255
			}
		}
	}
	return c
}
func TestBoardGeometry(t *testing.T) {
	b := BoardSpec{Width: 800, Height: 500, Region: Rect{12, 4, 612, 304}, Rows: 3, Columns: 6, Question: "symbol", Labels: "XY"}
	g, e := b.grid(800, 500)
	if e != nil || g.cell(2, 5) != image.Rect(512, 204, 612, 304) {
		t.Fatal(e)
	}
	if _, e = b.grid(799, 500); e != ErrDisplay {
		t.Fatal(e)
	}
	b.Region.Right++
	if b.valid() {
		t.Fatal("fractional pitch")
	}
}
func TestBoardReplayGeometry(t *testing.T) {
	c := replayCase(t)
	b := c.Board
	g, err := b.grid(b.Width, b.Height)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < b.Rows*b.Columns; i++ {
		r := g.cell(i/b.Columns, i%b.Columns)
		if r.Empty() || !r.In(g.Region) || r.Size() != g.cell(0, 0).Size() {
			t.Fatal(i)
		}
	}
	t.Log(len(c.Frames), g.Region, g.cell(0, 0).Size())
}

func replayTurn(b BoardSpec, f boardFrame) Turn {
	p := fixtureSample(f.Sequence, 1, make(chan struct{}))
	p.Width, p.Height, p.Pixels = b.Width, b.Height, f.pixels
	g, _ := b.grid(p.Width, p.Height)
	return Turn{Sample: p, Grid: g}
}

func TestBoardReplayCache(t *testing.T) {
	c := replayCase(t)
	s := Session{task: Task{Board: &c.Board}}
	for i, f := range c.Frames {
		tr := replayTurn(c.Board, f)
		n := 0
		err := s.scanBoard(&tr, func(_ Stage, _ string, r *image.Rectangle) (string, error) {
			n++
			tr.Branches = append(tr.Branches, Inference{})
			return "X", nil
		}, func(Stage) error { return nil })
		if err != nil || n != f.Misses || len(tr.Grid.Cells) != len(f.Expected) {
			t.Fatal(i, n, err)
		}
		t.Log(f.Sequence, "misses", n, "unique", len(s.tiles))
	}
}
func TestBoardCacheLifecycle(t *testing.T) {
	s := Session{tiles: tileCache{{}: cellReading{Label: "X"}}}
	if err := s.pin(fixtureSample(1, 2, make(chan struct{}))); err != nil || len(s.tiles) != 0 {
		t.Fatal(err)
	}
}

func TestBoardRejectsUnclassifiedCell(t *testing.T) {
	b := BoardSpec{Width: 2, Height: 2, Region: Rect{0, 0, 2, 2}, Rows: 1, Columns: 1, Labels: "AZ", Question: "class"}
	s := Session{task: Task{Board: &b}}
	for _, raw := range []string{"?", "Z more", "B", ""} {
		tr := replayTurn(b, boardFrame{pixels: make([]byte, 16)})
		err := s.scanBoard(&tr, func(Stage, string, *image.Rectangle) (string, error) { return raw, nil }, func(Stage) error { return nil })
		if err != ErrOutput || len(s.tiles) != 0 {
			t.Fatal(raw, err)
		}
	}
}

func TestBoardAssembly(t *testing.T) {
	b := BoardSpec{Rows: 1, Columns: 2, Labels: "AB"}
	cells := []cellReading{{Sequence: 1, Label: "A"}, {Sequence: 2, Label: "B"}}
	fr := FrameRef{Sequence: 2}
	state, err := b.assemble(fr, cells)
	if err != nil || state.Rows[0] != "AB" || state.Counts["B"] != 1 {
		t.Fatal(state, err)
	}
	for _, bad := range [][]cellReading{cells[:1], {{Sequence: 3, Label: "A"}, cells[1]}, {{Sequence: 1, Label: "?"}, cells[1]}} {
		if _, err = b.assemble(fr, bad); err != ErrOutput {
			t.Fatal(bad)
		}
	}
}

func TestBoardCandidates(t *testing.T) {
	l := Layout{Empty: "E", Movable: "AB", Goal: []string{"AABBEX"}}
	state := &BoardState{Rows: []string{"AEBABX"}, Counts: map[string]int{"A": 2, "B": 2, "E": 1, "X": 1}}
	opts, err := l.options(state)
	if err != nil || len(opts) != 1 || opts[0].Label != "A" {
		t.Fatal(opts, err)
	}
	for _, v := range []string{"DRAG CELL 1,1 | CELL 1,2", "DRAG CELL 1,4 | CELL 1,3", "DRAG CELL 1,5 | CELL 1,2"} {
		d, _ := parseDecision(v)
		if acceptsPair(opts, d) {
			t.Fatal(v)
		}
	}
	state.Rows = []string{"AEBAXB"}
	if _, err = l.options(state); err == nil {
		t.Fatal("moved protected item")
	}
}
