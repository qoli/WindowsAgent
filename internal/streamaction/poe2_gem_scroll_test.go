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
	paged     bool
	railStamp string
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
	switch u.fault {
	case "measured", "round-trip", "return-drift":
		y = 321
	case "higher", "return-shift":
		y = 315
	case "missing-first":
		y = 355
	}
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
		if u.scrolls > 0 && u.offset == 0 {
			if u.fault == "round-trip" {
				y++
			}
			if u.fault == "return-drift" || u.fault == "return-shift" {
				y += 2
			}
		}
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
	if u.scrolls > 0 && u.offset == 0 {
		if u.fault == "return-drift" {
			height -= 2
		}
		if u.fault == "round-trip" {
			height--
		}
	}
	return stop, []int{y, y + height - 1}
}

func (u *gemScrollUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	u.nested = u
	// A focused scan can jump directly from the first pinned tab to Gems.
	if id == "poe2/stash-section-click" && in["x"] == int64(756) && u.panel == "STASH" &&
		(u.tab == 1 && in["y"] == int64(175) || u.tab == 4 && in["y"] == int64(104)) {
		if err := u.sectionClick.ValidateInput(in); err != nil {
			return nil, err
		}
		u.jumps++
		if u.fault == "panel-lost" {
			u.panel = "UNKNOWN"
		} else if u.tab == 1 {
			u.tab = 4
		} else {
			u.tab = 1
		}
		return json.Marshal(snapshotObject{})
	}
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
		if u.views > 0 && u.offset != 0 && in["gemViewport"] != true {
			return nil, errors.New("left an unrestored viewport")
		}
		if in["gemViewport"] != true {
			break
		}
		tab, ok := in["expectedTab"].(snapshotObject)
		if !ok || tab["index"] != int64(4) || tab["count"] != int64(4) || in["verifyLayout"] != "GEMS_VISIBLE" {
			return nil, errors.New("unpinned viewport")
		}
		beforeScroll := u.fault == "rail-read" && u.counts == 1 && u.views == 2 && u.scrolls == 0
		afterScroll := u.offset != 0 && u.scrolls == 1 && u.views == 3 && u.fault != "rail-read"
		if strings.HasPrefix(u.fault, "rail-") && (beforeScroll || afterScroll) {
			if u.railStamp == "" {
				if in["probeSideRail"] != true {
					return nil, errors.New("missing probe")
				}
				u.railStamp = u.stamp()
				return json.Marshal(snapshotObject{"processId": 7, "capturedAt": u.railStamp, "panel": "UNKNOWN", "inputMode": "UNKNOWN", "layout": "NONE", "section": 0, "selected": 0, "tabCount": 0, "obstructedRow": 2})
			}
			if in["probeSideRail"] != nil {
				return nil, errors.New("repeated probe")
			}
			switch u.fault {
			case "rail-blocked", "rail-read":
				return nil, errors.New("SNAPSHOT_TAB_CHANGED reason=SIDE_RAIL")
			case "rail-stale":
				return json.Marshal(snapshotObject{"processId": 7, "capturedAt": u.railStamp})
			case "rail-wrong":
				return json.Marshal(snapshotObject{"processId": 7, "capturedAt": u.stamp(), "panel": "STASH", "inputMode": "KEYBOARD", "layout": "GEMS_VISIBLE", "selected": 3, "tabCount": 4})
			}
		}
		if u.offset != 0 && u.fault == "selection" {
			return nil, errors.New("lost selection")
		}
		return json.Marshal(snapshotObject{"processId": 7, "panel": "STASH", "inputMode": "KEYBOARD", "selected": 4, "tabCount": 4, "layout": "GEMS_VISIBLE", "section": 0, "capturedAt": u.stamp(), "gemRows": rows})
	case "poe2/gem-scroll":
		if err := u.wheel.ValidateInput(in); err != nil {
			return nil, err
		}
		seek := u.views > 0 && u.offset > 0 && u.copies == 0 && u.counts == 0 && in["notches"] == int64(8)
		returning := u.counts == 2 && u.copies == u.total && in["notches"] == int64(8)
		if !u.paged && !seek && !returning && (u.views < 3 || u.counts != 1) {
			return nil, errors.New("unverified scroll")
		}
		u.scrolls++
		if u.fault == "driver" || u.fault == "return-driver" && returning {
			return nil, errors.New("wheel failed")
		}
		if u.fault == "cancel-scroll" {
			u.cancel()
			return nil, ctx.Err()
		}
		if u.fault != "frozen" {
			if in["notches"] == int64(-8) {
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
		case u.fault == "seek-change" && u.views == 3:
			cells[0]["state"] = "EMPTY"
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
	case "poe2/snapshot-copy":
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
		detail := snapshotDetail("Sample", "Normal", "Gem", "Level: 4")
		if u.fault == "oversized" {
			lines := make([]string, 16)
			for i := range lines {
				lines[i] = strings.Repeat("X", 110)
			}
			detail["sections"] = [][]string{{}, lines}
		}
		return json.Marshal(detail)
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
	wheel, cp := point("gem-scroll"), key("snapshot-copy")
	if wheel.ValidateExposure(false) == nil || wheel.ValidateExposure(true) != nil {
		t.Fatal("wheel exposure")
	}
	for _, p := range [][3]int{{819, 480, -8}, {820, 481, 8}, {820, 480, -2}, {820, 480, 0}, {820, 480, 9}} {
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
	// Sparse levels followed by three rows of the same level. The last
	// movement is clipped, so the return passes a different middle view.
	wrapped := []int{4, 1, 3, 1, 5, 4, 2, 5, 8, 2, 12, 12, 2}
	for _, tc := range []struct {
		name, fault    string
		offset, wheels int
		want           string
	}{
		{"middle", "", 160, 5, ""},
		{"return-rounding", "round-trip", 0, 4, ""},
		{"measured", "measured", 160, 5, ""},
		{"higher", "higher", 160, 5, ""},
		{"missing-first", "missing-first", 0, 0, "GEM_TOP"},
		{"bottom", "", -1, 6, ""},
		{"stuck", "frozen", 160, 1, "GEM_SCROLL"},
		{"wrong-selection", "selection", 160, 0, "lost selection"},
		{"lost-thumb", "no-rail", 160, 0, "GEM_TOP"},
		{"top-change", "seek-change", 160, 1, "GEM_CHANGED"},
		{"bad-travel", "drift", 160, 1, "GEM_OVERLAP"},
	} {
		t.Run("seek-"+tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ui := base
			ui.cancel, ui.fault = cancel, tc.fault
			u := &gemScrollUI{snapshotUI: &ui, wheel: wheel, copyPkg: cp, sizes: sparse, step: 160}
			u.init()
			u.offset = tc.offset
			if tc.offset < 0 {
				u.offset = u.end
			}
			rep := &fixtureReporter{}
			_, err := (Runner{Sleep: immediateSleep}).Run(ctx, snapshot, snapshotObject{"modifier": "CTRL", "expectedProcessId": 7, "clipboard": true, "checkpoint": snapshotObject{"pages": []any{4}}}, u, rep)
			if u.scrolls != tc.wheels {
				t.Fatalf("wheels=%d err=%v", u.scrolls, err)
			}
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) || u.copies != 0 {
					t.Fatal(err, u.copies)
				}
				return
			}
			events, _ := json.Marshal(rep.payloads)
			if err != nil || u.offset != 0 || u.copies != 53 || (tc.offset != 0 && !strings.Contains(string(events), "TOP_VERIFIED")) || !strings.Contains(string(events), "DATA_VERIFIED") || !strings.Contains(string(events), `"field":"restored"`) {
				t.Fatal(err, u.offset, u.copies)
			}
		})
	}
	t.Run("checkpoint-before-return", func(t *testing.T) {
		ui := base
		ui.fault = "return-driver"
		u := &gemScrollUI{snapshotUI: &ui, wheel: wheel, copyPkg: cp, sizes: sparse, step: 160}
		u.init()
		rep := &fixtureReporter{}
		_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), snapshot, snapshotObject{"modifier": "CTRL", "expectedProcessId": 7, "clipboard": true, "checkpoint": snapshotObject{"pages": []any{4}}}, u, rep)
		events, _ := json.Marshal(rep.payloads)
		if err == nil || !strings.Contains(err.Error(), "wheel failed") || u.copies != 53 || u.scrolls != 3 || !strings.Contains(string(events), `"returnPending":true`) || !strings.Contains(string(events), `"field":"commit"`) || strings.Contains(string(events), `"field":"restored"`) {
			t.Fatal(err, u.scrolls, u.copies)
		}
	})
	t.Run("focused", func(t *testing.T) {
		input := snapshotObject{"modifier": "CTRL", "expectedProcessId": 7, "gemTab": 4}
		for _, tab := range []any{0, 25, 1.2, "4", nil} {
			if snapshot.ValidateInput(snapshotObject{"modifier": "CTRL", "expectedProcessId": 7, "gemTab": tab}) == nil {
				t.Fatalf("invalid gem tab %v", tab)
			}
		}
		for _, tc := range []struct {
			panel, mode, fault string
			start, keys, jumps int
			want               string
		}{
			{"STASH", "KEYBOARD", "", 1, 0, 2, "COMPLETE"},
			{"STASH", "KEYBOARD", "panel-lost", 1, 0, 1, "PANEL_MISMATCH"},
			{"STASH", "KEYBOARD", "", 3, 2, 0, "COMPLETE"},
			{"STASH", "KEYBOARD", "", 4, 0, 0, "COMPLETE"},
			{"STASH", "KEYBOARD", "missing-count", 4, 0, 0, "PARTIAL"},
			{"STASH", "CONTROLLER", "", 3, 0, 0, "GEM_SELECTION"},
			{"HUD", "KEYBOARD", "", 3, 0, 0, "PANEL_MISMATCH"},
			{"STASH", "KEYBOARD", "stuck", 3, 1, 0, "TAB_CHANGED"},
		} {
			ui := base
			ui.panel, ui.mode, ui.tab, ui.fault = tc.panel, tc.mode, tc.start, tc.fault
			u := &gemScrollUI{snapshotUI: &ui, wheel: wheel, copyPkg: cp, sizes: wrapped, step: 288}
			u.init()
			raw, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), snapshot, input, u, &fixtureReporter{})
			if u.tab != tc.start || u.tabKeys != tc.keys || u.jumps != tc.jumps || u.offset != 0 || strings.Count(strings.Join(u.children, " "), "poe2/select-stash-tab")+strings.Count(strings.Join(u.children, " "), "poe2/gem-window") != len(u.children) || u.clicks != 0 {
				t.Fatalf("unexpected navigation for %+v: %v, %v", tc, u.commands, err)
			}
			if tc.want != "COMPLETE" && tc.want != "PARTIAL" {
				if err == nil || !strings.Contains(err.Error(), tc.want) || u.scrolls != 0 || u.copies != 0 || u.scans != 0 {
					t.Fatalf("unsafe entry for %+v: %v", tc, err)
				}
				continue
			}
			var out snapshotObject
			if err != nil || u.scans != 1 || json.Unmarshal(raw, &out) != nil || len(out) != 4 || out["stash"] != nil || out["characterImage"] != nil {
				t.Fatalf("unexpected focused result for %+v: %v", tc, err)
			}
			page := out["gemPage"].(snapshotObject)
			if page["result"] != tc.want || page["index"] != float64(4) || len(page["items"].([]any)) != u.copies || (tc.want == "COMPLETE" && (u.copies != u.total || u.counts != 2)) {
				t.Fatalf("wrong coverage for %+v", tc)
			}
		}
	})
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
		{"measured", []int{2, 12, 12, 12, 8, 12, 12, 6, 10, 1}, 160, 2, 87, "COMPLETE"},
		{"round-trip", sparse, 160, 4, 53, "COMPLETE"},
		{"return-shift", sparse, 160, 4, 53, "COMPLETE"},
		{"return-drift", sparse, 160, 4, 53, "GEM_SCROLL"},
		{"one", single(1), 160, 2, 25, "COMPLETE"}, {"seven", single(7), 160, 2, 31, "COMPLETE"}, {"full", single(12), 160, 2, 36, "COMPLETE"},
		// Seven rows with 50 gems, then a four-row overlap with a 237 px thumb.
		{"sparse-152", []int{1, 12, 10, 11, 10, 1, 5, 10, 5, 6, 7, 7, 7, 7, 7, 7, 7, 7, 7, 6, 6, 6}, 287, 12, 152, "COMPLETE"},
		{"sparse-multistep", sparse, 160, 4, 53, "COMPLETE"},
		{"wrapped-level", wrapped, 288, 4, 61, "COMPLETE"},
		{"dense-large-step", full, 288, 14, 500, "COMPLETE"},
		{"oversized", full, 288, 14, 500, "limit is 925000"},
		{"insufficient-overlap", full, 630, 1, 132, "GEM_OVERLAP"},
		{"capacity", full, 160, 26, 500, "COMPLETE"},
		{"sparse-one-step", sparse, 300, 2, 53, "COMPLETE"},
		{"clipped-steps", sparse, 61, 8, 53, "COMPLETE"},
		{"multiple-wraps", []int{12, 12, 12, 12, 12, 12, 12, 12, 12, 12, 12, 12, 12, 12, 3}, 160, 4, 171, "COMPLETE"},
		{"top-wrap", []int{2, 2, 2, 2, 2, 12, 3}, 160, 0, 25, "COMPLETE"},
		{"upper-copy", single(1)[:7], 160, 0, 24, "PARTIAL"},
		{"no-rail", single(7), 160, 0, 24, "PARTIAL"}, {"missing-count", sparse, 160, 0, 27, "PARTIAL"},
		{"unknown", single(7), 160, 0, 24, "PARTIAL"},
		{"no-update", single(7), 160, 2, 31, "PARTIAL"}, {"driver", single(7), 160, 1, 24, "wheel failed"}, {"cancel-scroll", single(7), 160, 1, 24, "cancel"},
		{"rail-read", single(7), 160, 0, 24, "reason=SIDE_RAIL"},
		{"rail-clear", single(7), 160, 2, 31, "COMPLETE"},
		{"rail-blocked", single(7), 160, 1, 24, "reason=SIDE_RAIL"},
		{"rail-stale", single(7), 160, 1, 24, "STALE_FRAME"},
		{"rail-wrong", single(7), 160, 1, 24, "expected=4/4 selected=3 count=4"},
		{"old-frame", single(7), 160, 1, 24, "STALE_FRAME"}, {"pid", single(7), 160, 1, 24, "PID_CHANGED"}, {"selection", single(7), 160, 1, 24, "lost selection"},
		{"top-moved", single(7), 160, 0, 24, "GEM_CHANGED"}, {"frozen", single(7), 160, 1, 24, "GEM_OVERLAP"},
		{"bad-thumb", single(7), 160, 1, 24, "GEM_SCROLL reason=TRAVEL"}, {"drift", single(7), 160, 1, 24, "GEM_OVERLAP reason=GEOMETRY"},
		{"wrong-stop", single(7), 160, 1, 24, "GEM_OVERLAP reason=STOP"}, {"overlap", single(7), 160, 1, 24, "GEM_OVERLAP reason=CONTENT"}, {"hole", single(7), 160, 1, 24, "GEM_COUNT"},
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
				if d == 90*time.Millisecond {
					hovers++
				}
				return immediateSleep(ctx, d)
			}}).Run(ctx, snapshot, snapshotObject{"modifier": "CTRL", "expectedProcessId": 7, "clipboard": true}, u, rep)
			events, _ := json.Marshal(u.navigation.payloads)
			if strings.HasPrefix(tc.fault, "rail-") && strings.Count(string(events), "SIDE_RAIL") != 1 {
				t.Fatal("missing rail diagnostic", err, u.views)
			}
			if hovers != u.copies || u.scrolls != tc.scrolls || u.copies != tc.copies {
				t.Fatalf("unexpected scroll, hover or copy count %d/%d/%d: %v", u.scrolls, hovers, u.copies, err)
			}
			if tc.fault == "oversized" {
				if err == nil || !strings.Contains(err.Error(), tc.want) || len(raw) != 0 || u.tab != 3 {
					t.Fatal("oversize not rejected", err, u.tab)
				}
				return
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
			for _, item := range g.Items {
				checkSnapshotDetails(t, item)
			}
			if tc.fault == "dense-large-step" {
				t.Logf("500 synthetic gems in snapshot: %d bytes", len(raw))
			}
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
					var event struct{ Count int }
					if err := json.Unmarshal(raw, &event); err != nil || event.Count != 8 {
						t.Fatal("missing wheel magnitude", string(raw))
					}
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
