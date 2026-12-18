package main

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestClientLogIsolatesAreaAndProcess(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Client.txt")
	c := clientLog{path: path, pid: 123, started: time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local)}
	const valid = "2026/12/18 12:00:00 152300 abcd [DEBUG Client 123] Generating level 2 area \"G1_2\" with seed 777\r\n"
	put := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(area string, changed bool) {
		got, err := c.read()
		if err != nil || changed != got || area != c.area {
			t.Fatalf("client state %q %v %v", c.area, got, err)
		}
	}
	put("2026/12/18 09:00:00 152300 abcd [DEBUG Client 123] Generating level 1 area \"G1_1\" with seed 7\n" +
		"2026/12/18 12:00:00 152300 abcd [DEBUG Client 124] Generating level 1 area \"G1_1\" with seed 7\n" +
		"2026/12/18 12:00:00 152300 abcd [INFO Client 123] : " + valid)
	check("", true)
	put(valid[:len(valid)-1])
	check("", true)
	put(valid)
	check("G1_2", true)
	check("G1_2", false)
	put(valid + valid)
	check("G1_2", true)
	if c.level != 2 || c.previous != "G1_2" {
		t.Fatal("same-area re-entry")
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	put("")
	check("", true)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := c.read(); err == nil {
		t.Fatal("missing log swallowed")
	}
}

func TestAtlasClassificationAndSegment(t *testing.T) {
	img := shifted(0, 0).pixels
	for x := 0; x < 9; x++ {
		img[cy*width+cx-4+x] = rgb{255, 149, 10}
	}
	for x := 30; x < 58; x++ {
		img[38*width+x] = rgb{95, 99, 160}
	}
	for y := 15; y < 28; y++ {
		for x := 76; x < 85; x++ {
			img[y*width+x] = rgb{252, 125, 36}
		}
	}
	var a atlas
	t0 := time.Unix(1777777777, 995000000)
	f, err := a.sample(t0, img)
	if err != nil || f.Player == nil || len(f.Tiles) == 0 || len(f.Transitions) != 0 {
		t.Fatal("first fix", err)
	}
	for _, tile := range f.Tiles {
		m, err := png.Decode(bytes.NewReader(tile.Mask))
		if err != nil || m.Bounds().Dx() != 256 {
			t.Fatal("invalid rendered mask")
		}
		if tile.Origin[0] == -256 && tile.Origin[1] == -256 {
			_, _, _, alpha := m.At(256+35-cx, 256+38-cy).RGBA()
			if alpha == 0 {
				t.Fatal("negative map coordinates lost")
			}
		}
	}
	again, err := a.sample(t0.Add(1020*time.Millisecond), img)
	if err != nil || again.Segment != f.Segment || len(again.Transitions) != 1 {
		t.Fatal("jitter broke tracking")
	}
	hidden, _ := a.sample(t0.Add(2*time.Second), new(crop))
	if hidden.Player != nil || hidden.Aim != nil || hidden.Status != "hidden" || len(hidden.Tiles) == 0 {
		t.Fatal("hidden view")
	}
	gap, _ := a.sample(t0.Add(4*time.Second), new(crop))
	if gap.Segment == f.Segment || len(gap.Tiles)+len(gap.Trail)+len(gap.Transitions) > 0 {
		t.Fatal("history carried across gap")
	}
}
