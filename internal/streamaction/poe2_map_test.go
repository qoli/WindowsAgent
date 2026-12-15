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

	"github.com/qoli/WindowsAgent/internal/pointeraction"
)

type mapHoverUI struct {
	fault              string
	ticks, reads, park int
	move               *pointeraction.Package
}

func (m *mapHoverUI) Call(ctx context.Context, id string, in map[string]any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.ticks++
	stamp := fmt.Sprintf("2026-01-01T12:00:%02dZ", m.ticks)
	if m.fault == "stale" {
		stamp = "2026-01-01T12:00:01Z"
	}
	switch id {
	case "poe2/map-observe":
		chapter := 4
		if m.fault == "drift" && m.ticks > 1 {
			chapter = 3
		}
		side, x, y := "BELOW", 1332, 416
		if strings.HasPrefix(m.fault, "above") {
			side, x, y = "ABOVE", 1117, 855
		}
		icon := "round"
		if m.fault == "seasonal" {
			icon = "shield"
		}
		if m.fault == "above-town" {
			icon = "town"
		}
		if m.fault == "cave" {
			icon = "cave"
		}
		if m.fault == "locked" {
			icon = "question"
		}
		return json.Marshal(map[string]any{"chapter": chapter, "processId": 7, "capturedAt": stamp, "count": 1, "x": x, "y": y, "icon": icon, "side": side, "blueCore": (icon == "round" && m.fault != "contradiction") || icon == "shield", "blueRing": icon == "town" || icon == "cave"})
	case "poe2/map-move":
		if err := m.move.ValidateInput(in); err != nil {
			return nil, err
		}
		if fmt.Sprint(in["x"]) == "150" {
			m.park++
		}
		return json.Marshal(map[string]any{"observedX": in["x"], "observedY": in["y"]})
	case "poe2/map-text-12":
		m.reads++
		if m.fault == "offline" {
			return nil, errors.New("OCR unavailable")
		}
		provider := "DirectML"
		if m.fault == "provider" {
			provider = "CPU"
		}
		models := map[string]any{"provider": provider, "adapterIndex": 0, "detectionArtifactId": "ppocrv6-small-det-onnx-official", "recognitionArtifactId": "ppocrv6-small-rec-onnx-official-w480"}
		frame := map[string]any{"width": 2560, "height": 1440, "foreground": map[string]any{"executableName": "PathOfExileSteam.exe", "processId": 7}}
		ev := map[string]any{"frame": frame, "image": map[string]any{"width": 560, "height": 468}, "capturedAt": stamp}
		labels := []string{"地點", "怪物等級：42", "點擊以移動至地點"}
		if m.fault == "other" || m.fault == "unstable" && m.reads == 2 {
			labels[2] = "點擊以移動至別處"
		}
		switch m.fault {
		case "above-script":
			labels[0], labels[2] = "淹没之城", "點擊以移動至淹沒之城"
		case "script":
			labels[0], labels[2] = "小岛", "點擊以移動至小島"
		case "quest":
			labels[2] = "探索地點"
		}
		regions := []any{}
		for idx, txt := range labels {
			x, y := 319, []int{59, 93, 242}[idx]
			if strings.HasPrefix(m.fault, "above") {
				x, y = 158, []int{95, 129, 240}[idx]
			}
			if (m.fault == "above-town" && idx == 1) || (m.fault == "missing-title" && idx == 0) || (m.fault == "missing-level" && idx == 1) ||
				((m.fault == "locked" || m.fault == "cave") && idx == 2) || (m.fault == "footer-only" && idx != 2) {
				continue
			}
			regions = append(regions, map[string]any{"points": []any{map[string]int{"x": x, "y": y}}, "detectionConfidence": .99, "recognitionConfidence": .97, "text": txt})
		}
		return json.Marshal(map[string]any{"evidence": ev, "models": models, "regions": regions})
	}
	return nil, fmt.Errorf("unexpected child %s", id)
}

func TestPoE2MapWaypoints(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(root, "map-waypoints"))
	if err != nil {
		t.Fatal(err)
	}
	move, err := pointeraction.Load(filepath.Join(root, "map-move"))
	if err != nil {
		t.Fatal(err)
	}
	for _, fault := range []string{"ok", "above-town", "above-script", "missing-title", "missing-level", "footer-only", "script", "quest", "locked", "cave", "seasonal", "contradiction", "stale", "drift", "other", "unstable", "offline", "provider", "cancel"} {
		t.Run(fault, func(t *testing.T) {
			m := &mapHoverUI{fault: fault, move: move}
			reporter := &fixtureReporter{}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			sleep := func(ctx context.Context, d time.Duration) error {
				if fault == "cancel" && d > time.Millisecond*200 {
					cancel()
				}
				return ctx.Err()
			}
			out, err := (Runner{Sleep: sleep}).Run(ctx, pkg, map[string]any{"expectedProcessId": 7}, m, reporter)
			if fault == "seasonal" {
				if err != nil || m.park != 1 || m.reads != 0 || !strings.Contains(string(out), `"availability":"UNSUPPORTED"`) {
					t.Fatalf("seasonal: %s, %v", out, err)
				}
				return
			}
			if m.park != 2 {
				t.Fatalf("park count=%d err=%v", m.park, err)
			}
			want := map[string]string{
				"ok": "AVAILABLE", "above-town": "AVAILABLE", "above-script": "AVAILABLE", "missing-title": "AVAILABLE", "missing-level": "AVAILABLE", "script": "AVAILABLE",
				"locked": "WALK_FROM_NEIGHBOR", "cave": "WALK_FROM_NEIGHBOR", "contradiction": "UNKNOWN", "other": "UNKNOWN", "unstable": "UNKNOWN", "footer-only": "UNKNOWN", "quest": "UNKNOWN",
			}[fault]
			if want != "" {
				slots := `"availableSlots":[]`
				if want == "AVAILABLE" {
					slots = `"availableSlots":[1]`
				}
				if err != nil || m.reads != 2 || !strings.Contains(string(out), slots) || !strings.Contains(string(out), `"availability":"`+want+`"`) || len(reporter.payloads) != 4 {
					t.Fatalf("out=%s err=%v", out, err)
				}
			} else if err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
}
