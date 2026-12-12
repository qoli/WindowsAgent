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

type scanCaller struct {
	mode                 string
	scans, moves, copies int
	park                 bool
	cancel               context.CancelFunc
	move                 *pointeraction.Package
	copyPkg              *inputaction.Package
}

func (c *scanCaller) Call(ctx context.Context, id string, in map[string]any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if id == "poe2/inventory-grid" {
		c.scans++
		n, pid := c.scans, 7
		if c.mode == "stale" {
			n = 1
		}
		if c.mode == "pid" && n > 1 {
			pid++
		}
		slots := make([]string, 60)
		for i := range slots {
			slots[i] = "EMPTY"
			if c.mode == "full" || i == 0 || i == 59 {
				slots[i] = "OCCUPIED"
			}
		}
		if c.mode == "unknown" {
			slots[1] = "UNKNOWN"
		}
		if c.mode == "changed" && n == 3 {
			slots[11] = "OCCUPIED"
		}
		times := make([]string, 6)
		for i := range times {
			times[i] = fmt.Sprintf("2026-01-01T00:00:%02dZ", n*6+i)
		}
		return json.Marshal(map[string]any{"source": "resident-wgc", "processId": pid, "times": times, "cells": slots})
	}
	if fmt.Sprint(in["expectedProcessId"]) != "7" {
		return nil, errors.New("unpinned cursor")
	}
	switch id {
	case "poe2/inventory-move":
		if err := c.move.ValidateInput(in); err != nil {
			return nil, err
		}
		c.moves++
		c.park = fmt.Sprint(in["x"]) == "2170"
		return json.RawMessage(`{}`), nil
	case "poe2/inventory-copy":
		if c.park {
			return nil, errors.New("copied footer")
		}
		if err := c.copyPkg.ValidateInput(in); err != nil {
			return nil, err
		}
		c.copies++
		if c.cancel != nil {
			c.cancel()
			return nil, ctx.Err()
		}
		if c.mode == "foreign" {
			return nil, errors.New("foreign clipboard")
		}
		if c.mode == "staleText" && c.copies == 2 {
			return json.RawMessage(`{"status":"NO_UPDATE"}`), nil
		}
		return json.RawMessage(`{"status":"FRESH","fields":["Gem","Normal","Example"]}`), nil
	}
	return nil, fmt.Errorf("unexpected input %s", id)
}
func TestPoE2Scan(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(root, "inventory-scan"))
	if err != nil {
		t.Fatal(err)
	}
	move, err := pointeraction.Load(filepath.Join(root, "inventory-move"))
	if err != nil {
		t.Fatal(err)
	}
	cp, err := inputaction.Load(filepath.Join(root, "inventory-copy"))
	if err != nil {
		t.Fatal(err)
	}
	if cp.ValidateExposure(false) == nil || cp.ValidateExposure(true) != nil {
		t.Fatal("copy exposure")
	}
	for _, mode := range []string{"grid", "copy", "unknown", "staleText", "full", "stale", "pid", "changed", "foreign", "cancel", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c := &scanCaller{mode: mode, move: move, copyPkg: cp}
			in := map[string]any{"mode": "COPY", "layout": "KEYBOARD", "modifier": "CTRL"}
			if mode == "grid" {
				in = map[string]any{"mode": "GRID", "layout": "KEYBOARD"}
			}
			if mode == "invalid" {
				delete(in, "modifier")
			}
			if mode == "full" {
				in["layout"] = "CONTROLLER"
				in["modifier"] = "WIN_AS_CTRL"
			}
			if mode == "cancel" {
				c.cancel = cancel
			}
			report := &fixtureReporter{}
			out, err := (Runner{Sleep: immediateSleep}).Run(ctx, pkg, in, c, report)
			if bad := map[string]string{"invalid": "schema", "cancel": "cancel", "stale": "Stale", "pid": "PID", "changed": "occupancy", "foreign": "foreign"}[mode]; bad != "" {
				if err == nil || !strings.Contains(err.Error(), bad) {
					t.Fatalf("expected %s got %v", bad, err)
				}
				if mode == "invalid" && c.scans > 0 || c.moves > 0 && !c.park {
					t.Fatalf("unsafe cleanup %+v", c)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Cells                     []map[string]any
				Result                    string
				Occupied, Unknown, Copied int
			}
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatal(err)
			}
			if len(got.Cells) != 60 || strings.Contains(string(mustMarshalRows(t, report.payloads)), "Example") {
				t.Fatal("wrong output or leaked header")
			}
			if mode == "grid" {
				if c.scans != 2 || c.moves+c.copies != 0 || got.Occupied != 2 {
					t.Fatal(c)
				}
				return
			}
			want := 2
			if mode == "full" {
				want = 60
			}
			if c.scans != 3 || c.copies != want || c.moves != want+2 || !c.park {
				t.Fatal(c)
			}
			if mode == "unknown" || mode == "staleText" {
				if got.Result != "PARTIAL" {
					t.Fatal(got.Result)
				}
			} else if got.Result != "COMPLETE" || got.Copied != want {
				t.Fatal(got.Result)
			}
			if mode == "staleText" && (got.Copied != 1 || got.Cells[59]["name"] != nil) {
				t.Fatal("stale text reused")
			}
		})
	}
}

func TestPoE2ItemHeaderContract(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/inventory-copy")
	pkg, err := inputaction.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(pkg.Manifest.Gesture.FieldPattern)
	for _, sample := range []string{"物品種類: 頭部\r\n稀有度: 稀有\r\n範例\r\n--------\r\n未鑑定", "Item Class: Gems\nRarity: Normal\nExample\nBase\n--------\nfooter"} {
		fields := pattern.FindStringSubmatch(sample)
		if len(fields) != 4 {
			t.Fatal("header not matched")
		}
		result := map[string]any{"status": "FRESH", "fields": []any{fields[1], fields[2], fields[3]}}
		if err := pkg.ValidateOutput(result); err != nil {
			t.Fatal(err)
		}
	}
	if pattern.MatchString("unrelated\nItem Class: Gems\nRarity: Normal\nExample\n--------") || pkg.ValidateOutput(map[string]any{"status": "NO_UPDATE", "fields": []any{"old"}}) == nil {
		t.Fatal("invalid header accepted")
	}
}
