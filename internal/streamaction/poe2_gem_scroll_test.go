package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
)

type gemScrollUI struct {
	*snapshotUI
	wheel                          *pointeraction.Package
	copyPkg                        *inputaction.Package
	sizes, centers                 []int
	step, offset, end, total       int
	scrolls, views, copies, counts int
	seen                           map[[2]int]bool
}

// Simulate scrolling the content, including clipping on the last step.
// The UI never hands the scanner global positions or unobserved slots.
func (u *gemScrollUI) init() {
	y := 322
	for i, n := range u.sizes {
		if i != 0 {
			if u.sizes[i-1] == 12 {
				y += 64
			} else {
				y += 107
			}
		}
		u.total += n
		u.centers = append(u.centers, y)
	}
	if y > 964 {
		u.end = y - 958
	}
	u.seen = make(map[[2]int]bool)
}

func (u *gemScrollUI) visible() (int, []int) {
	start := 0
	var rows []int
	for _, center := range u.centers {
		y := center - u.offset
		if y < 284 {
			start++
			continue
		}
		if y <= 964 {
			rows = append(rows, y)
		}
	}
	return start, rows
}

func (u *gemScrollUI) thumb() (string, []int) {
	if u.end == 0 || u.fault == "no-rail" {
		return "OTHER", []int{}
	}
	height := (739*739 + (739+u.end)/2) / (739 + u.end)
	y := 257 + (u.offset*(739-height)+u.end/2)/u.end
	stop := "MIDDLE"
	if u.offset == 0 {
		stop = "TOP"
	} else if u.offset == u.end {
		stop = "BOTTOM"
	}
	if u.offset != 0 {
		switch u.fault {
		case "wrong-stop":
			stop = "TOP"
		case "bad-thumb":
			height -= 5
		case "drift":
			y -= 18
		}
	}
	return stop, []int{y, y + height - 1}
}

func (u *gemScrollUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if u.tab != 4 {
		return u.snapshotUI.Call(ctx, id, in)
	}
	start, rows := u.visible()
	switch id {
	case "poe2/gem-count":
		u.counts++
		raw, err := u.snapshotUI.Call(ctx, id, in)
		if err != nil {
			return nil, err
		}
		total := u.total
		if u.fault == "changed-count" && u.counts == 2 || u.fault == "wrong-count" {
			total++
		}
		count := fmt.Sprintf("%d/500", total)
		if u.fault == "missing-count" {
			count = "?"
		}
		return json.RawMessage(strings.Replace(string(raw), "1/500", count, 1)), nil
	case "poe2/snapshot-panel":
		if u.offset != 0 && in["gemViewport"] != true {
			return nil, errors.New("left an unrestored viewport")
		}
		if in["gemViewport"] != true {
			break
		}
		tab, ok := in["expectedTab"].(snapshotObject)
		if !ok || tab["index"] != int64(4) || tab["count"] != int64(4) || in["verifyLayout"] != "GEMS_VISIBLE" {
			return nil, errors.New("unpinned viewport")
		}
		if u.offset != 0 && u.fault == "selection" {
			return nil, errors.New("lost selection")
		}
		return json.Marshal(snapshotObject{"processId": 7, "panel": "STASH", "inputMode": "KEYBOARD", "selected": 4, "tabCount": 4, "layout": "GEMS_VISIBLE", "section": 0, "capturedAt": u.stamp(), "gemRows": rows})
	case "poe2/gem-scroll":
		if err := u.wheel.ValidateInput(in); err != nil {
			return nil, err
		}
		if u.views < 3 || u.counts != 1 {
			return nil, errors.New("unverified scroll")
		}
		u.scrolls++
		if u.fault == "driver" {
			return nil, errors.New("wheel failed")
		}
		if u.fault == "cancel-scroll" {
			u.cancel()
			return nil, ctx.Err()
		}
		if u.fault != "frozen" {
			if in["notches"] == int64(-2) {
				u.offset = min(u.end, u.offset+u.step)
			} else {
				u.offset = max(0, u.offset-u.step)
			}
		}
		return json.Marshal(snapshotObject{"notches": in["notches"]})
	case "poe2/stash-grid":
		if fmt.Sprint(in["gemViewport"]) != fmt.Sprint(rows) || in["layout"] != "GEMS_VISIBLE" || in["profiles"] != nil {
			return nil, errors.New("invalid viewport request")
		}
		if u.views == 0 {
			u.scans++
		}
		u.views++
		stop, thumb := u.thumb()
		cells := make([]snapshotObject, 0, len(rows)*12)
		for i, y := range rows {
			for j := 0; j < 12; j++ {
				state := "EMPTY"
				if j < u.sizes[start+i] {
					state = "OCCUPIED"
				}
				cells = append(cells, snapshotObject{"row": i + 1, "column": j + 1, "x": 72 + 64*j, "y": y, "state": state})
			}
		}
		stamp, pid := u.stamp(), 7
		switch {
		case u.fault == "unknown" && u.offset == 0:
			cells[2]["state"] = "UNKNOWN"
		case u.fault == "old-frame" && u.views == 4:
			stamp = "1970-01-01T00:00:00Z"
		case u.fault == "pid" && u.views == 4:
			pid++
		case u.fault == "overlap" && u.views == 4, u.fault == "restore" && u.views == 6, u.fault == "top-moved" && u.views == 3:
			cells[1]["state"] = "EMPTY"
		case u.fault == "tail-moved" && u.views == 5:
			cells[78]["state"] = "EMPTY"
		case u.fault == "hole" && u.views == 4:
			cells[72]["state"] = "EMPTY"
		case u.fault == "duplicate" && u.views == 4:
			cells[73] = cells[72]
		case u.fault == "unknown-lower" && u.views == 4:
			cells[77]["state"] = "UNKNOWN"
		}
		return json.Marshal(snapshotObject{"processId": pid, "times": []string{stamp}, "source": "resident-wgc", "gemScroll": stop, "gemThumb": thumb, "cells": cells})
	case "poe2/stash-copy":
		if err := u.copyPkg.ValidateInput(in); err != nil {
			return nil, err
		}
		x, y := int(in["x"].(int64)), int(in["y"].(int64))
		r, c := -1, (x-72)/64
		for i, center := range rows {
			if y == center {
				r = start + i
			}
		}
		if in["gemViewport"] != true || r < 0 || x != 72+c*64 || c < 0 || c >= u.sizes[r] || in["modifier"] != "CTRL" {
			return nil, errors.New("unrelated gem copy")
		}
		pos := [2]int{r + 1, c + 1}
		if u.seen[pos] {
			return nil, fmt.Errorf("replayed gem %v", pos)
		}
		u.seen[pos] = true
		u.copies++
		if u.fault == "no-update" && r == 7 && c == 1 || u.fault == "upper-copy" && u.copies == 1 {
			return json.Marshal(snapshotObject{"status": "NO_UPDATE"})
		}
		return json.Marshal(snapshotObject{"status": "FRESH", "fields": []string{"Sample", "Normal", "Gem", "-"}})
	}
	return u.snapshotUI.Call(ctx, id, in)
}

func TestPoE2GemScroll(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	snapshot, err := Load(filepath.Join(root, "snapshot"))
	if err != nil {
		t.Fatal(err)
	}
	key := func(name string) *inputaction.Package {
		pkg, err := inputaction.Load(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return pkg
	}
	point := func(name string) *pointeraction.Package {
		pkg, err := pointeraction.Load(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return pkg
	}
	base := snapshotUI{panel: "HUD", section: 2, key: key("snapshot-key"), click: point("snapshot-click"), sectionClick: point("stash-section-click"), move: point("stash-move")}
	wheel, cp := point("gem-scroll"), key("stash-copy")
	if wheel.ValidateExposure(false) == nil || wheel.ValidateExposure(true) != nil {
		t.Fatal("wheel exposure")
	}
	for _, p := range [][3]int{{819, 480, -2}, {820, 481, 2}, {820, 480, -1}, {820, 480, 0}, {820, 480, 3}} {
		if wheel.ValidateInput(snapshotObject{"expectedProcessId": 7, "x": p[0], "y": p[1], "notches": p[2]}) == nil {
			t.Fatal("unbounded wheel", p)
		}
	}
	for _, pkg := range []interface{ ValidateInput(any) error }{cp, base.move} {
		for _, y := range []int{283, 284, 477, 964, 965, 1010} {
			in := snapshotObject{"expectedProcessId": 7, "x": 72, "y": y, "gemViewport": true}
			if _, ok := pkg.(*inputaction.Package); ok {
				in["modifier"] = "CTRL"
			}
			if (pkg.ValidateInput(in) == nil) != (y >= 284 && y <= 964) {
				t.Fatalf("unsafe gem binding at %d", y)
			}
			in["x"], in["y"] = 58, 343
			if pkg.ValidateInput(in) == nil {
				t.Fatal("gem viewport accepted ordinary grid coordinate")
			}
			in["x"], in["y"] = 72, 477
			delete(in, "gemViewport")
			if pkg.ValidateInput(in) == nil {
				t.Fatal("variable gem coordinate without viewport")
			}
		}
	}
	single := func(n int) []int { return []int{2, 2, 2, 2, 2, 2, 12, n} }
	sparse := []int{1, 5, 4, 2, 5, 8, 2, 12, 12, 2}
	full := make([]int, 42)
	for i := range full {
		full[i] = 12
	}
	full[41] = 8
	for _, tc := range []struct {
		fault                 string
		sizes                 []int
		step, scrolls, copies int
		want                  string
	}{
		{"one", single(1), 160, 2, 25, "COMPLETE"}, {"seven", single(7), 160, 2, 31, "COMPLETE"}, {"full", single(12), 160, 2, 36, "COMPLETE"},
		{"sparse-multistep", sparse, 160, 4, 53, "COMPLETE"},
		{"capacity", full, 160, 26, 500, "COMPLETE"},
		{"sparse-one-step", sparse, 300, 2, 53, "COMPLETE"},
		{"clipped-steps", sparse, 61, 8, 53, "COMPLETE"},
		{"multiple-wraps", []int{12, 12, 12, 12, 12, 12, 12, 12, 12, 12, 12, 12, 12, 12, 3}, 160, 4, 171, "COMPLETE"},
		{"top-wrap", []int{2, 2, 2, 2, 2, 12, 3}, 160, 0, 25, "COMPLETE"},
		{"upper-copy", single(1)[:7], 160, 0, 24, "PARTIAL"},
		{"no-rail", single(7), 160, 0, 24, "PARTIAL"}, {"missing-count", sparse, 160, 0, 27, "PARTIAL"},
		{"unknown", single(7), 160, 0, 24, "PARTIAL"},
		{"no-update", single(7), 160, 2, 31, "PARTIAL"}, {"driver", single(7), 160, 1, 24, "wheel failed"}, {"cancel-scroll", single(7), 160, 1, 24, "cancel"},
		{"old-frame", single(7), 160, 1, 24, "STALE_FRAME"}, {"pid", single(7), 160, 1, 24, "PID_CHANGED"}, {"selection", single(7), 160, 1, 24, "lost selection"},
		{"top-moved", single(7), 160, 0, 24, "GEM_CHANGED"}, {"frozen", single(7), 160, 1, 24, "GEM_OVERLAP"},
		{"bad-thumb", single(7), 160, 1, 24, "GEM_SCROLL"}, {"drift", single(7), 160, 1, 24, "GEM_OVERLAP"},
		{"wrong-stop", single(7), 160, 1, 24, "GEM_OVERLAP"}, {"overlap", single(7), 160, 1, 24, "GEM_OVERLAP"}, {"hole", single(7), 160, 1, 24, "GEM_COUNT"},
		{"unknown-lower", single(7), 160, 1, 24, "GEM_GEOMETRY"}, {"duplicate", single(7), 160, 1, 24, "GEM_GEOMETRY"}, {"tail-moved", single(7), 160, 1, 31, "GEM_CHANGED"},
		{"restore", single(7), 160, 2, 31, "GEM_RESTORE"}, {"changed-count", single(7), 160, 2, 31, "GEM_COUNT"}, {"wrong-count", single(7), 160, 1, 24, "GEM_COUNT"},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ui := base
			ui.cancel, ui.fault = cancel, tc.fault
			u := &gemScrollUI{snapshotUI: &ui, wheel: wheel, copyPkg: cp, sizes: tc.sizes, step: tc.step}
			u.init()
			_, top := u.visible()
			rep := &fixtureReporter{}
			hovers := 0
			raw, err := (Runner{Sleep: func(ctx context.Context, d time.Duration) error {
				if d == 140*time.Millisecond {
					hovers++
				}
				return immediateSleep(ctx, d)
			}}).Run(ctx, snapshot, snapshotObject{"modifier": "CTRL", "expectedProcessId": 7}, u, rep)
			if hovers != u.copies || u.scrolls != tc.scrolls || u.copies != tc.copies {
				t.Fatalf("unexpected scroll, hover or copy count %d/%d/%d: %v", u.scrolls, hovers, u.copies, err)
			}
			if tc.want != "COMPLETE" && tc.want != "PARTIAL" {
				if err == nil || !strings.Contains(err.Error(), tc.want) || u.tab != 4 {
					t.Fatal(tc.want, err, u.tab)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				Stash struct {
					Result string
					Tabs   []struct {
						Items, Unresolved []snapshotObject
						SlotsChecked      int
						GemOverflow       snapshotObject
					}
				}
			}
			if err := json.Unmarshal(raw, &result); err != nil {
				t.Fatal(err)
			}
			g := result.Stash.Tabs[3]
			if result.Stash.Result != tc.want || u.offset != 0 || u.tab != 3 {
				t.Fatal("coverage", result.Stash.Result, u.offset, len(g.Items), len(g.Unresolved))
			}
			for _, item := range append(g.Items, g.Unresolved...) {
				pos := [2]int{int(item["row"].(float64)), int(item["column"].(float64))}
				if item["reason"] != "UNKNOWN" && (!u.seen[pos] || item["section"] != nil) {
					t.Fatalf("invented position %v", pos)
				}
				delete(u.seen, pos)
			}
			wheels, restored := 0, 0
			for _, raw := range rep.payloads {
				if strings.Contains(string(raw), `"SCROLL"`) {
					wheels++
				}
				if strings.Contains(string(raw), `"RESTORED"`) {
					restored++
				}
			}
			if wheels != tc.scrolls || (wheels > 0) != (restored == 1) {
				t.Fatalf("missing scroll events %d/%d", wheels, restored)
			}
			if len(u.seen) != 0 {
				t.Fatalf("lost positions %v", u.seen)
			}
			if tc.scrolls == 0 {
				if g.GemOverflow != nil || g.SlotsChecked != 12*len(top) || u.counts != 1 {
					t.Fatal("invented overflow")
				}
				return
			}
			var extra int
			for _, n := range u.sizes[len(top):] {
				extra += n
			}
			if g.SlotsChecked != 12*len(u.sizes) || g.GemOverflow["occupied"] != float64(extra) ||
				g.GemOverflow["addedSlots"] != float64(12*(len(u.sizes)-len(top))) ||
				len(g.GemOverflow["steps"].([]any)) != u.scrolls/2 || g.GemOverflow["returnSteps"] != float64(u.scrolls/2) || u.counts != 2 {
				t.Fatal("missing scroll proof", g.GemOverflow)
			}
		})
	}
}
