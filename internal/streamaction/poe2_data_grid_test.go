package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/puredecision"
	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

type gridReader struct {
	n, clock, sweeps, hover, measures int
	visited                           []int
	cells                             map[int]string
	classes                           map[int]string
	pure                              map[string]*scriptpackage.Package
	fault                             string
}

func (g *gridReader) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	g.clock++
	stamp := time.Unix(int64(g.clock), 0).UTC().Format(time.RFC3339)
	if p := g.pure[id]; p != nil {
		return puredecision.Run(ctx, p, in)
	}
	switch id {
	case "poe2/snapshot-panel":
		return json.Marshal(snapshotObject{"panel": "STASH", "inputMode": "KEYBOARD", "processId": 7, "selected": 1, "tabCount": 4, "layout": in["verifyLayout"], "capturedAt": stamp})
	case "poe2/stash-grid":
		if in["profiles"] != nil {
			return nil, fmt.Errorf("unexpected image profiles")
		}
		g.sweeps++
		offset := 0
		if in["layout"] == "QUAD_BOTTOM" {
			offset = 12 * g.n
		}
		slots := []snapshotObject{}
		for i := offset; i < offset+12*g.n; i++ {
			state := g.cells[i]
			if state == "" {
				state = "EMPTY"
			}
			if g.fault == "changed" && g.sweeps == 2 && i == 0 {
				state = "EMPTY"
			}
			slots = append(slots, snapshotObject{"row": 1 + i/g.n, "column": 1 + i%g.n, "x": 40 + 35*(i%g.n), "y": 186 + 35*(i/g.n), "state": state})
		}
		return json.Marshal(snapshotObject{"processId": 7, "times": []string{stamp}, "cells": slots})
	case "poe2/stash-move":
		if in["y"] != int64(1136) {
			g.hover = int((in["x"].(int64)-40)/35) + g.n*int((in["y"].(int64)-186)/35)
		}
		return json.Marshal(snapshotObject{})
	case "poe2/snapshot-copy":
		g.visited = append(g.visited, g.hover)
		if g.fault == "miss" {
			return json.Marshal(snapshotObject{"status": "NO_UPDATE"})
		}
		if g.classes[g.hover] == "" {
			return nil, fmt.Errorf("unexpected copy %d", g.hover)
		}
		return json.Marshal(snapshotDetail(g.classes[g.hover], "稀有", "相同名稱", "品質: 10%"))
	case "poe2/stash-footprint":
		g.measures++
		if len(g.visited) == 0 || in["checkOrigin"] != true || in["cornerCheck"] != true {
			return nil, fmt.Errorf("unguarded measurement")
		}
		box := snapshotObject{"processId": 7, "capturedAt": stamp, "width": 1, "height": 1}
		switch g.fault {
		case "miss", "guard":
			box["width"], box["height"], box["issue"] = 0, 0, "LEFT_GUARD"
		case "conflict":
			box["width"] = 2
		}
		return json.Marshal(box)
	}
	return nil, fmt.Errorf("unexpected action %s", id)
}

func TestPoE2DataGrid(t *testing.T) {
	scan := loadPoE2Stream(t, "stash-scan")
	pure := map[string]*scriptpackage.Package{}
	for _, name := range []string{"item-dimensions", "stash-coverage"} {
		path, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/" + name)
		p, e := scriptpackage.Load(path, "poe2/"+name)
		if e != nil {
			t.Fatal(e)
		}
		pure["poe2/"+name] = p
	}
	for _, test := range []struct {
		fault, layout, want string
		measures            int
	}{
		{"fixed", "NORMAL", "COMPLETE", 0}, {"fixed", "QUAD", "COMPLETE", 0}, {"mixed", "NORMAL", "COMPLETE", 1}, {"miss", "NORMAL", "PARTIAL", 1}, {"guard", "NORMAL", "PARTIAL", 1}, {"changed", "NORMAL", "occupancy changed", 0}, {"conflict", "NORMAL", "conflicts with grid", 2},
	} {
		t.Run(test.fault+test.layout, func(t *testing.T) {
			n := 12
			if test.layout == "QUAD" {
				n = 24
			}
			g := &gridReader{pure: pure, n: n, fault: test.fault, cells: map[int]string{0: "UNKNOWN"}, classes: map[int]string{0: "戒指"}}
			want := "[0]"
			switch test.fault {
			case "fixed":
				for r := 0; r < 3; r++ {
					for c := 0; c < 4; c++ {
						g.cells[r*n+c] = "OCCUPIED"
					}
				}
				g.cells[0] = "UNKNOWN"
				g.cells[n+1] = "UNKNOWN"
				g.cells[4] = "UNKNOWN"
				g.cells[5] = "OCCUPIED"
				g.classes = map[int]string{0: "胸甲", 2: "胸甲", 4: "戒指", 5: "戒指"}
				want = "[0 2 4 5]"
			case "mixed", "guard":
				g.classes[0] = "未知類別"
			case "conflict":
				g.classes[0] = "腰帶"
			}
			args := snapshotObject{"extentPolicy": "DATA_GRID", "layout": test.layout, "mode": "ITEMS", "itemDetails": true, "expectedTab": snapshotObject{"index": 1, "count": 4}, "expectedProcessId": 7, "modifier": "CTRL", "maxProbes": 4}
			raw, e := (Runner{Sleep: immediateSleep}).Run(context.Background(), scan, args, g, &fixtureReporter{})
			if fmt.Sprint(g.visited) != want || g.measures != test.measures {
				t.Fatal(g.visited, g.measures, e)
			}
			if test.fault == "changed" || test.fault == "conflict" {
				if e == nil || !strings.Contains(e.Error(), test.want) {
					t.Fatal(e)
				}
				return
			}
			var report struct {
				Result string
				Cells  []snapshotObject
				Probes int
			}
			if e != nil || json.Unmarshal(raw, &report) != nil || report.Result != test.want || report.Probes != len(g.visited) || g.sweeps != n/6 {
				t.Fatalf("%v %.250s", e, raw)
			}
			if test.fault == "fixed" && (report.Cells[0]["dataExtent"] != true || report.Cells[0]["height"] != 3.0 || report.Cells[1]["copy"] != nil || report.Cells[4]["width"] != 1.0) {
				t.Fatal(report.Cells[:6])
			}
			if test.want == "PARTIAL" && report.Cells[0]["unresolved"] != true {
				t.Fatal(report.Cells[0])
			}
		})
	}
}

func TestStashCoverageGeometry(t *testing.T) {
	path, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/stash-coverage")
	pkg, err := scriptpackage.Load(path, "poe2/stash-coverage")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mask               string
		index, width, next int
		claim              bool
	}{
		{"UOU", 1, 2, 3, true}, {"OO", 1, 1, 2, true}, {"OC", 1, 2, 0, false}, {"OE", 1, 2, 0, false},
		{"UO", 2, 1, 0, false}, {"CO", 2, 1, 0, true}, {strings.Repeat("E", 23) + "UO", 24, 2, 0, false},
		{"U" + strings.Repeat("E", 23) + "O", 25, 1, 0, false}, {"O" + strings.Repeat("E", 574) + "U", 1, 1, 576, true},
	} {
		mask := tc.mask + strings.Repeat("E", 576-len(tc.mask))
		raw, e := puredecision.Run(context.Background(), pkg, snapshotObject{"mask": mask, "size": 24, "index": tc.index, "width": tc.width, "height": 1})
		var out struct {
			Result    string
			NextIndex int
		}
		if e != nil || json.Unmarshal(raw, &out) != nil || (out.Result == "CLAIM") != tc.claim || out.NextIndex != tc.next {
			t.Fatal(tc.index, string(raw), e)
		}
	}
}
