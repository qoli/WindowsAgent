package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/inputaction"
)

type probeFixture struct {
	*cleanupPackages
	fault        string
	moves        [][2]int64
	observations int
	cancel       context.CancelFunc
}

func (f *probeFixture) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	switch id {
	case "poe2/stash-move":
		if err := f.move[id].ValidateInput(in); err != nil {
			return nil, err
		}
		x, y := in["x"].(int64), in["y"].(int64)
		f.moves = append(f.moves, [2]int64{x, y})
		if f.fault == "cursor" {
			x++
		}
		if f.fault == "cancel" {
			f.cancel()
		}
		return json.Marshal(snapshotObject{"observedX": x, "observedY": y})
	case "poe2/stash-footprint":
		if err := f.observe[id].ValidateInputs(in); err != nil {
			return nil, err
		}
		if in["cornerCheck"] != true || in["checkOrigin"] != true || in["row"] != int64(24) || in["column"] != int64(1) {
			return nil, fmt.Errorf("wrong probe %v", in)
		}
		f.observations++
		box := snapshotObject{"width": 1, "height": 1, "processId": 7, "capturedAt": fmt.Sprintf("2026-12-18T00:00:0%dZ", f.observations)}
		switch f.fault {
		case "stale":
			box["capturedAt"] = "2026-12-18T00:00:00Z"
		case "pid":
			box["processId"] = 8
		case "guard":
			box["width"], box["height"], box["issue"] = 0, 0, "ABOVE_GUARD"
		case "second", "budget":
			if f.observations == 1 {
				box["width"], box["height"], box["issue"] = 0, 0, "NON_RECTANGULAR"
			}
		}
		return json.Marshal(box)
	}
	return nil, fmt.Errorf("unexpected probe operation %s", id)
}

func TestPoE2ProbeFootprint(t *testing.T) {
	p := loadCleanup(t)
	for _, c := range []struct {
		fault, expected string
		attempts, moves int
	}{
		{"first", "VERIFIED", 1, 2}, {"second", "VERIFIED", 2, 3}, {"budget", "UNRESOLVED", 1, 2},
		{"cursor", "PROBE_CURSOR_CHANGED", 0, 1}, {"guard", "PROBE_CONFLICT", 1, 1},
		{"pid", "PROBE_STALE_OR_FOREIGN", 1, 1}, {"stale", "PROBE_STALE_OR_FOREIGN", 1, 1},
		{"cancel", "cancel", 0, 1}, {"range", "PROBE_OUTSIDE_GRID", 0, 0},
	} {
		t.Run(c.fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f := &probeFixture{cleanupPackages: p, fault: c.fault, cancel: cancel}
			in := snapshotObject{"layout": "QUAD", "row": 24, "column": 1, "expectedProcessId": 7, "after": "2026-12-18T00:00:00Z", "maxAttempts": 2}
			if c.fault == "budget" {
				in["maxAttempts"] = 1
			}
			if c.fault == "range" {
				in["layout"] = "NORMAL"
			}
			reporter := &fixtureReporter{}
			raw, err := (Runner{Sleep: immediateSleep}).Run(ctx, p.probe, in, f, reporter)
			if len(f.moves) != c.moves || f.observations != c.attempts {
				t.Fatal(err, f.moves, f.observations)
			}
			if c.moves > 0 && f.moves[0] != [2]int64{27, 1003} {
				t.Fatal(f.moves)
			}
			if c.moves == 3 && f.moves[1] != [2]int64{51, 978} {
				t.Fatal(f.moves)
			}
			if c.moves < 2 {
				if err == nil || !strings.Contains(err.Error(), c.expected) {
					t.Fatal(err)
				}
				return
			}
			var result snapshotObject
			if err != nil || json.Unmarshal(raw, &result) != nil || result["result"] != c.expected || result["attempts"] != float64(c.attempts) || len(reporter.types) != c.attempts || f.moves[c.moves-1] != [2]int64{40, 991} {
				t.Fatal(err, string(raw), f.moves, reporter.types)
			}
		})
	}
}

type scanProbeFixture struct {
	*stashCaller
	child           *Package
	frames, offsets int
}

func (f *scanProbeFixture) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	switch id {
	case "poe2/probe-item-footprint":
		if in["maxAttempts"] != int64(1) {
			return nil, fmt.Errorf("exceeded remaining budget: %v", in)
		}
		return (Runner{Sleep: immediateSleep}).Run(ctx, f.child, in, f, &fixtureReporter{})
	case "poe2/stash-footprint":
		f.frames++
		box := snapshotObject{"processId": 7, "capturedAt": fmt.Sprintf("2026-01-01T00:00:03.%03dZ", f.frames), "width": 1, "height": 1}
		if in["column"] == int64(12) && in["cornerCheck"] != true {
			box["width"], box["height"], box["issue"] = 0, 0, "NON_RECTANGULAR"
		}
		return json.Marshal(box)
	case "poe2/stash-move":
		if _, err := f.stashCaller.Call(ctx, id, in); err != nil {
			return nil, err
		}
		if in["x"] == int64(802) && in["y"] == int64(998) {
			f.offsets++
		}
		return json.Marshal(snapshotObject{"observedX": in["x"], "observedY": in["y"]})
	}
	return f.stashCaller.Call(ctx, id, in)
}

func TestPoE2ProbeScanBudget(t *testing.T) {
	p := loadCleanup(t)
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	scan, err := Load(filepath.Join(root, "stash-scan"))
	if err != nil {
		t.Fatal(err)
	}
	cp, err := inputaction.Load(filepath.Join(root, "stash-copy"))
	if err != nil {
		t.Fatal(err)
	}
	for _, left := range []int{0, 1} {
		f := &scanProbeFixture{stashCaller: &stashCaller{move: p.move["poe2/stash-move"], copyPkg: cp}, child: p.probe}
		in := snapshotObject{"mode": "ITEMS", "layout": "NORMAL", "expectedProcessId": 7, "modifier": "CTRL", "maxProbes": 2 + left}
		raw, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), scan, in, f, &fixtureReporter{})
		if err != nil || f.copies != 1+left || f.offsets != left || f.frames != 3+left || !f.parked {
			t.Fatal(err, f.copies, f.offsets, f.frames, string(raw))
		}
	}
}
