package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
)

func TestPoE2StashCopy(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/stash-copy")
	pkg, err := inputaction.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if pkg.ValidateExposure(false) == nil || pkg.ValidateExposure(true) != nil {
		t.Fatal("copy must be internal")
	}
	pattern := regexp.MustCompile(pkg.Manifest.Gesture.FieldPattern)
	for _, sample := range []struct{ raw, name, stack string }{
		{"物品種類: 可堆疊通貨\r\n稀有度: 通貨\r\n測試碎片\r\n--------\r\n堆疊數量: 1 / 10\r\n--------\r\n描述", "測試碎片", "1 / 10"},
		{"Item Class: Stackable Currency\nRarity: Currency\nExample\n--------\nStack Size: 1,000 / 1,000\n--------", "Example", "1,000 / 1,000"},
		{"Item Class: Stackable Currency\nRarity: Currency\nExample\n--------\nStack Size: 27/40\n--------", "Example", "27/40"},
		{"物品種類: 未切割的輔助寶石\n稀有度: 通貨\n範例（等級 1）\n--------\n描述", "範例（等級 1）", "-"},
		{"Item Class: Gloves\nRarity: Rare\nName\nBase\n--------\nLevel: 2", "Name", "-"},
	} {
		match := pattern.FindStringSubmatch(sample.raw)
		if len(match) != 5 || match[3] != sample.name || match[4] != sample.stack {
			t.Fatalf("projection %q", match)
		}
		if err := pkg.ValidateOutput(map[string]any{"status": "FRESH", "fields": []any{match[1], match[2], match[3], match[4]}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"old\nItem Class: A\nRarity: B\nC\n--------", "Item Class: A\nRarity: B\nC\nmissing", "unrelated text"} {
		if pattern.MatchString(bad) {
			t.Fatal("invalid header accepted")
		}
	}
}

type stashCaller struct {
	move                  *pointeraction.Package
	copyPkg               *inputaction.Package
	fault                 string
	sweeps, moves, copies int
	parked                bool
	cancel                context.CancelFunc
}

func (c *stashCaller) Call(ctx context.Context, id string, in map[string]any) (json.RawMessage, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if id == "poe2/snapshot-panel" {
		selection, stamp, layout := 1, 1, in["verifyLayout"].(string)
		if c.fault == "wrong-type" {
			layout = "NORMAL"
		}
		if c.sweeps > 0 {
			stamp = 2*c.sweeps + 2
			if c.fault == "new-tab" {
				selection++
			}
			if c.fault == "stale-panel" {
				stamp = 1
			}
		}
		return json.Marshal(map[string]any{"panel": "STASH", "layout": layout, "processId": 7, "selected": selection, "tabCount": 4,
			"capturedAt": fmt.Sprintf("2026-01-01T00:00:%02dZ", stamp)})
	}
	if id == "poe2/stash-grid" {
		c.sweeps++
		n := c.sweeps
		pid := 7
		if c.fault == "pid" && n == 2 {
			pid++
		}
		if c.fault == "stale" {
			n = 1
		}
		layout := in["layout"].(string)
		count := map[string]int{"NORMAL": 144, "CURRENCY": 51, "GEMS_FIRST_ROW": 12, "QUAD_TOP": 288, "QUAD_BOTTOM": 288}[layout]
		slots := make([]map[string]any, count)
		for i := range slots {
			state := "EMPTY"
			if i == 0 || i == count-1 {
				state = "OCCUPIED"
			}
			if c.fault == "unknown" && i == 1 || c.fault == "changed" && n == 3 && i == 1 {
				state = "UNKNOWN"
			}
			x, y := 84, 240
			if layout == "NORMAL" {
				x, y = 58+70*(i%12), 203+70*(i/12)
			}
			if layout == "GEMS_FIRST_ROW" {
				x, y = 72+64*i, 322
			}
			if layout == "CURRENCY" && i == count-1 {
				x, y = 687, 948
			}
			row, col := 1+i/24, 1+i%24
			if layout == "NORMAL" {
				row, col = 1+i/12, 1+i%12
			}
			if layout == "QUAD_BOTTOM" && c.fault != "duplicated-half" {
				row += 12
			}
			slots[i] = map[string]any{"state": state, "row": row, "column": col, "x": x, "y": y}
		}
		if c.fault == "truncated" {
			slots = slots[:count-1]
		}
		return json.Marshal(map[string]any{"source": "resident-wgc", "processId": pid, "times": []string{fmt.Sprintf("2026-01-01T00:00:%02dZ", n*2)}, "cells": slots})
	}
	if fmt.Sprint(in["expectedProcessId"]) != "7" {
		return nil, errors.New("wrong foreground")
	}
	switch id {
	case "poe2/stash-move":
		if err := c.move.ValidateInput(in); err != nil {
			return nil, err
		}
		c.moves++
		c.parked = fmt.Sprint(in["y"]) == "1136"
		return json.RawMessage("{}"), nil
	case "poe2/stash-copy":
		if c.parked {
			return nil, errors.New("copy on footer")
		}
		if err := c.copyPkg.ValidateInput(in); err != nil {
			return nil, err
		}
		c.copies++
		if c.cancel != nil {
			c.cancel()
			return nil, ctx.Err()
		}
		if c.fault == "foreign" {
			return nil, errors.New("foreign clipboard")
		}
		if c.fault == "no-update" && c.copies == 2 {
			return json.RawMessage(`{"status":"NO_UPDATE"}`), nil
		}
		stack := "4 / 40"
		if c.fault == "fraction" {
			stack = "5/4"
		}
		if c.fault == "missing" {
			stack = "-"
		}
		return json.Marshal(map[string]any{"status": "FRESH", "fields": []string{"可堆疊通貨", "通貨", "Example", stack}})
	}
	return nil, fmt.Errorf("unexpected child %s", id)
}
func TestPoE2StashScan(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(root, "stash-scan"))
	if err != nil {
		t.Fatal(err)
	}
	move, err := pointeraction.Load(filepath.Join(root, "stash-move"))
	if err != nil {
		t.Fatal(err)
	}
	cp, err := inputaction.Load(filepath.Join(root, "stash-copy"))
	if err != nil {
		t.Fatal(err)
	}
	for _, fault := range []string{"grid", "wrong-type", "duplicated-half", "new-tab", "stale-panel", "normal", "gems", "copy", "no-update", "missing", "unknown", "stale", "pid", "fraction", "changed", "cancel", "foreign", "invalid", "truncated"} {
		t.Run(fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c := &stashCaller{fault: fault, move: move, copyPkg: cp}
			in := map[string]any{"layout": "CURRENCY", "mode": "COPY", "modifier": "WIN_AS_CTRL"}
			switch fault {
			case "grid", "wrong-type", "duplicated-half", "new-tab", "stale-panel":
				in = map[string]any{"layout": "QUAD", "mode": "GRID"}
			case "normal":
				in["layout"] = "NORMAL"
			case "gems":
				in["layout"] = "GEMS_FIRST_ROW"
			case "invalid":
				delete(in, "modifier")
			case "cancel":
				c.cancel = cancel
			}
			report := &fixtureReporter{}
			out, err := (Runner{Sleep: immediateSleep}).Run(ctx, pkg, in, c, report)
			if c.moves > 0 && !c.parked {
				t.Fatal("pointer not parked")
			}
			if bad := map[string]string{"invalid": "schema", "cancel": "cancel", "pid": "PID", "stale": "Stale", "fraction": "fraction", "foreign": "foreign", "changed": "occupancy", "truncated": "Incomplete", "wrong-type": "layout", "new-tab": "selection", "stale-panel": "Stale", "duplicated-half": "order"}[fault]; bad != "" {
				if err == nil || !strings.Contains(err.Error(), bad) {
					t.Fatalf("want %s got %v", bad, err)
				}
				if (fault == "pid" || fault == "stale" || fault == "invalid" || fault == "truncated") && c.copies != 0 {
					t.Fatal("unsafe copy")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Cells  []map[string]any
				Result string
				Copied int
			}
			if err = json.Unmarshal(out, &got); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(mustMarshalRows(t, report.payloads)), "Example") {
				t.Fatal("item in progress event")
			}
			if fault == "grid" {
				if c.moves+c.copies != 0 || c.sweeps != 4 || len(got.Cells) != 576 {
					t.Fatal("unexpected GRID calls")
				}
				return
			}
			if c.copies != 2 || c.sweeps != 3 || c.moves != 4 {
				t.Fatalf("%+v", c)
			}
			partial := fault == "no-update" || fault == "unknown" || fault == "missing"
			if (got.Result == "PARTIAL") != partial {
				t.Fatal(got.Result)
			}
			if fault == "no-update" && (got.Copied != 1 || got.Cells[50]["name"] != nil) {
				t.Fatal("stale copy")
			}
			if fault != "missing" && got.Cells[0]["stackSize"] != float64(4) {
				t.Fatal(got.Cells[0])
			}
		})
	}
}
