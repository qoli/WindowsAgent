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
	wheel                  *pointeraction.Package
	copyPkg                *inputaction.Package
	bottom                 bool
	scrolls, views, copies int
	counts, extra          int
}

func (u *gemScrollUI) cells(lower, scanned bool) []snapshotObject {
	rows := []int{322, 429, 536, 643, 750, 857, 964}
	start := 1
	if lower {
		rows = []int{359, 466, 573, 680, 787, 894, 958}
		start = 2
	}
	var out []snapshotObject
	for i, y := range rows {
		row := start + i
		n := 2
		if row == 7 {
			n = 12
		} else if row == 8 {
			n = u.extra
		}
		for j := 0; j < 12; j++ {
			c := snapshotObject{"row": row, "column": j + 1, "state": "EMPTY"}
			if !scanned {
				c["x"], c["y"] = 72+64*j, y
			}
			if j < n {
				c["state"] = "OCCUPIED"
				if scanned {
					c["width"], c["height"] = 1, 1
					if u.fault == "upper-copy" && row == 1 && j == 0 {
						c["copy"] = "NO_UPDATE"
					} else {
						c["copy"], c["name"], c["itemClass"], c["rarity"] = "FRESH", "Gem", "Sample", "Normal"
					}
				}
			}
			out = append(out, c)
		}
	}
	return out
}

func (u *gemScrollUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if u.tab != 4 {
		return u.snapshotUI.Call(ctx, id, in)
	}
	switch id {
	case "poe2/stash-scan":
		u.scans++
		return json.Marshal(snapshotObject{
			"layout": "GEMS_VISIBLE", "mode": "ITEMS", "processId": 7, "source": "resident-wgc",
			"times": []string{u.stamp()}, "verifiedTimes": []string{u.stamp()}, "cells": u.cells(false, true),
			"occupied": 24, "unknown": 0, "result": "COMPLETE",
		})
	case "poe2/gem-count":
		u.counts++
		raw, err := u.snapshotUI.Call(ctx, id, in)
		if err != nil {
			return nil, err
		}
		total := 24 + u.extra
		if u.fault == "changed-count" && u.counts == 2 {
			total++
		}
		return json.RawMessage(strings.Replace(string(raw), "1/500", fmt.Sprintf("%d/500", total), 1)), nil
	case "poe2/snapshot-panel":
		if (in["gemBottom"] == true) != u.bottom {
			return nil, errors.New("wrong pinned viewport")
		}
		if u.bottom && u.fault == "selection" {
			return nil, errors.New("lost selection")
		}
	case "poe2/gem-scroll":
		if err := u.wheel.ValidateInput(in); err != nil {
			return nil, err
		}
		if u.scrolls > 1 || !u.bottom && (u.views != 1 || in["notches"] != int64(-2)) ||
			u.bottom && (u.views != 3 || in["notches"] != int64(2)) {
			return nil, errors.New("unverified or repeated scroll")
		}
		u.scrolls++
		if u.fault == "driver" {
			return nil, errors.New("wheel failed")
		}
		if u.fault == "cancel-scroll" {
			u.cancel()
			return nil, ctx.Err()
		}
		u.bottom = !u.bottom
		return json.Marshal(snapshotObject{"notches": in["notches"]})
	case "poe2/stash-grid":
		u.views++
		stop := "TOP"
		if u.bottom {
			stop = "BOTTOM"
		}
		if in["gemViewport"] != stop || in["layout"] != "GEMS_VISIBLE" || in["profiles"] != nil {
			return nil, errors.New("invalid viewport request")
		}
		cells := u.cells(u.bottom, false)
		stamp, pid := u.stamp(), 7
		switch {
		case u.fault == "no-rail":
			stop = "OTHER"
		case u.fault == "old-frame" && u.views == 2:
			stamp = "1970-01-01T00:00:00Z"
		case u.fault == "pid" && u.views == 2:
			pid++
		case u.fault == "wrong-stop" && u.views == 2:
			stop = "TOP"
		case u.fault == "overlap" && u.views == 2, u.fault == "restore" && u.views == 4:
			cells[0]["state"] = "EMPTY"
		case u.fault == "tail-moved" && u.views == 3, u.fault == "hole" && u.views == 2:
			cells[72]["state"] = "EMPTY"
		case u.fault == "duplicate" && u.views == 2:
			cells[73] = cells[72]
		}
		return json.Marshal(snapshotObject{"processId": pid, "times": []string{stamp}, "source": "resident-wgc", "gemScroll": stop, "cells": cells})
	case "poe2/stash-copy":
		if err := u.copyPkg.ValidateInput(in); err != nil {
			return nil, err
		}
		if !u.bottom || u.views != 2 || u.copies >= u.extra || in["x"] != int64(72+64*u.copies) || in["y"] != int64(958) || in["modifier"] != "CTRL" {
			return nil, errors.New("replayed or unrelated copy")
		}
		u.copies++
		if u.fault == "no-update" && u.copies == 2 {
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
	for _, tc := range []struct {
		fault                  string
		extra, scrolls, copies int
		want                   string
	}{
		{"one", 1, 2, 1, "COMPLETE"}, {"seven", 7, 2, 7, "COMPLETE"}, {"full", 12, 2, 12, "COMPLETE"},
		{"upper-copy", 0, 0, 0, "PARTIAL"}, {"no-rail", 7, 0, 0, "PARTIAL"}, {"oversize", 13, 0, 0, "PARTIAL"},
		{"no-update", 7, 2, 7, "PARTIAL"}, {"driver", 7, 1, 0, "wheel failed"}, {"cancel-scroll", 7, 1, 0, "cancel"},
		{"old-frame", 7, 1, 0, "STALE_FRAME"}, {"pid", 7, 1, 0, "PID_CHANGED"}, {"selection", 7, 1, 0, "lost selection"},
		{"wrong-stop", 7, 1, 0, "GEM_OVERLAP"}, {"overlap", 7, 1, 0, "GEM_OVERLAP"}, {"hole", 7, 1, 0, "GEM_COUNT"},
		{"duplicate", 7, 1, 0, "GEM_GEOMETRY"}, {"tail-moved", 7, 1, 7, "GEM_CHANGED"}, {"restore", 7, 2, 7, "GEM_RESTORE"},
		{"changed-count", 7, 2, 7, "GEM_COUNT"},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ui := base
			ui.cancel, ui.fault = cancel, tc.fault
			u := &gemScrollUI{snapshotUI: &ui, wheel: wheel, copyPkg: cp, extra: tc.extra}
			rep := &fixtureReporter{}
			hovers := 0
			raw, err := (Runner{Sleep: func(ctx context.Context, d time.Duration) error {
				if d == 140*time.Millisecond {
					hovers++
				}
				return immediateSleep(ctx, d)
			}}).Run(ctx, snapshot, snapshotObject{"modifier": "CTRL"}, u, rep)
			if hovers != u.copies {
				t.Fatalf("got %d hover waits for %d copies", hovers, u.copies)
			}
			if u.scrolls != tc.scrolls || u.copies != tc.copies {
				t.Fatalf("unexpected scroll or copy count %d/%d: %v", u.scrolls, u.copies, err)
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
			if result.Stash.Result != tc.want || u.bottom || len(g.Items)+len(g.Unresolved) != 24+u.copies || u.tab != 3 {
				t.Fatal("coverage", result.Stash.Result, u.bottom, len(g.Items), len(g.Unresolved))
			}
			if tc.scrolls == 0 {
				if g.GemOverflow != nil || g.SlotsChecked != 84 {
					t.Fatal("invented overflow")
				}
				return
			}
			if g.SlotsChecked != 96 || g.GemOverflow["occupied"] != float64(tc.extra) || u.views != 4 || u.counts != 2 {
				t.Fatal("missing scroll proof", g.GemOverflow)
			}
			for _, item := range g.Items[24:] {
				if item["row"] != 8. || item["section"] != nil {
					t.Fatal("new gem lost its logical position")
				}
			}
		})
	}
}
