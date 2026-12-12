package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/pointeraction"
)

type rowFrame struct {
	icons     string
	highlight int
}

type rowCaller struct {
	frames                    []rowFrame
	calls                     int
	inputs                    []string
	cancelOnPick              context.CancelFunc
	stale, changedPID, reject bool
}

func (c *rowCaller) Call(ctx context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if id == "poe2/bottom-row" {
		if len(c.frames) == 0 {
			return nil, errors.New("unexpected extra observation")
		}
		f := c.frames[0]
		c.frames = c.frames[1:]
		cells := []string{}
		for _, ch := range f.icons {
			cells = append(cells, map[rune]string{'G': "GEM", 'B': "SHARD", 'S': "SCROLL", '.': "EMPTY", '?': "UNKNOWN"}[ch])
		}
		c.calls++
		stamp, pid := c.calls, 7
		if c.stale {
			stamp = 1
		}
		if c.changedPID && c.calls > 1 {
			pid++
		}
		return json.Marshal(map[string]any{"schemaVersion": 1, "source": "resident-wgc", "processId": pid, "capturedAt": fmt.Sprintf("2026-01-01T00:00:%02dZ", stamp), "cells": cells, "highlight": f.highlight})
	}
	if id != "poe2/inventory-click" && id != "poe2/inventory-move" {
		return nil, fmt.Errorf("unexpected child %s", id)
	}
	root, _ := filepath.Abs(filepath.Join("../../Rules/PathOfExileSteam.exe/Actions", strings.TrimPrefix(id, "poe2/")))
	pkg, err := pointeraction.Load(root)
	if err != nil {
		return nil, err
	}
	if err = pkg.ValidateInput(inputs); err != nil {
		return nil, err
	}
	if fmt.Sprint(inputs["expectedProcessId"]) != "7" {
		return nil, errors.New("missing foreground pin")
	}
	c.inputs = append(c.inputs, fmt.Sprintf("%s:%v", strings.TrimPrefix(id, "poe2/inventory-"), inputs["x"]))
	if id == "poe2/inventory-click" {
		if c.reject {
			return nil, errors.New("pointer rejected")
		}
		if c.cancelOnPick != nil {
			c.cancelOnPick()
		}
	}
	return json.RawMessage(`{}`), nil
}

func loadRow(t *testing.T) *Package {
	t.Helper()
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/compact-bottom-row")
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func TestPoE2Compact(t *testing.T) {
	const start = "GBS........."
	const last = ".........GBS"
	caller := &rowCaller{frames: []rowFrame{
		{start, 3}, {start, 0},
		{start, 0}, {"GB.........S", 12}, {"GB.........S", 0},
		{"G.........BS", 11}, {"G.........BS", 0},
		{last, 10}, {last, 0}, {last, 0},
	}}
	reporter := &fixtureReporter{}
	out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadRow(t), map[string]any{"mode": "APPLY"}, caller, reporter)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"move:2503", "click:1403", "move:2503", "click:1877", "move:2170", "click:1351", "move:2433", "click:1825", "move:2170", "click:1298", "move:2363", "click:1772", "move:2170"}
	if !reflect.DeepEqual(caller.inputs, want) || len(caller.frames) != 0 || !strings.Contains(string(out), `"result":"VERIFIED"`) {
		t.Fatalf("calls=%v output=%s", caller.inputs, out)
	}
	events := string(mustMarshalRows(t, reporter.payloads))
	if !strings.Contains(events, `"decision":"WAIT"`) || !strings.Contains(events, `"phase":"FINAL"`) {
		t.Fatal(events)
	}
}

func mustMarshalRows(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPoE2PreviewSelectionAndNoOp(t *testing.T) {
	pkg := loadRow(t)
	anchor := map[string]any{"x": 1804, "y": 1107, "item": "SHARD"}
	caller := &rowCaller{frames: []rowFrame{{"GB.........S", 0}}}
	out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, map[string]any{"mode": "PREVIEW", "anchors": []any{anchor}}, caller, &fixtureReporter{})
	if err != nil || len(caller.inputs) != 0 || !strings.Contains(string(out), `"moves":[{"destination":11,"item":"SHARD","source":2}]`) || !strings.Contains(string(out), `"result":"PLANNED"`) {
		t.Fatalf("out=%s err=%v", out, err)
	}
	caller = &rowCaller{frames: []rowFrame{{".........GBS", 0}, {".........GBS", 0}}}
	out, err = (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, map[string]any{"mode": "APPLY"}, caller, &fixtureReporter{})
	if err != nil || len(caller.inputs) != 0 || !strings.Contains(string(out), `"moves":[]`) {
		t.Fatalf("out=%s err=%v", out, err)
	}
}

func TestPoE2FailClosed(t *testing.T) {
	pkg := loadRow(t)
	start := rowFrame{"G...........", 0}
	carry := rowFrame{"...........G", 12}
	for _, tc := range []struct {
		name   string
		frames []rowFrame
		clicks int
		reason string
	}{
		{"unknown", []rowFrame{{"G.....?.....", 0}}, 0, "ambiguous"},
		{"duplicate", []rowFrame{{"GG..........", 0}}, 0, "ambiguous"},
		{"stale", []rowFrame{start, start}, 0, "READY"},
		{"pid", []rowFrame{start, start}, 0, "READY"},
		{"anchor", []rowFrame{start}, 0, "does not match"},
		{"rejected", []rowFrame{start, start}, 1, "pointer rejected"},
		{"already carrying", []rowFrame{start, {"G..........S", 12}}, 0, "READY"},
		{"no pickup", []rowFrame{start, start, start, start, start}, 1, "CARRY"},
		{"unexpected change", []rowFrame{start, start, {".....S.....G", 12}}, 1, "CARRY"},
		{"no placement", []rowFrame{start, start, carry, carry, carry, carry}, 2, "PLACED"},
		{"cancel", []rowFrame{start, start}, 1, "context canceled"},
		{"deadline", []rowFrame{start}, 0, "exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			caller := &rowCaller{frames: tc.frames, stale: tc.name == "stale", changedPID: tc.name == "pid", reject: tc.name == "rejected"}
			inputs := map[string]any{"mode": "APPLY"}
			runner := Runner{Sleep: immediateSleep}
			switch tc.name {
			case "cancel":
				caller.cancelOnPick = cancel
			case "anchor":
				inputs["anchors"] = []any{map[string]any{"item": "GEM", "x": 2000, "y": 1105}}
			case "deadline":
				now := time.Unix(0, 0)
				runner.Now = func() time.Time { now = now.Add(16 * time.Second); return now }
			}
			_, err := runner.Run(ctx, pkg, inputs, caller, &fixtureReporter{})
			if err == nil || !strings.Contains(err.Error(), tc.reason) || strings.Count(strings.Join(caller.inputs, ","), "click:") != tc.clicks {
				t.Fatalf("inputs=%v error=%v", caller.inputs, err)
			}
		})
	}
	for _, bad := range []map[string]any{{}, {"mode": "APPLY", "anchors": []any{}}, {"mode": "APPLY", "x": 1}, {"mode": "AUTO"}} {
		if pkg.ValidateInput(bad) == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}
