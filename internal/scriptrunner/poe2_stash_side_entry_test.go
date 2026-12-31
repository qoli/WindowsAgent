package scriptrunner

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/qoli/WindowsAgent/internal/scriptpackage"
	"path/filepath"
	"testing"
)

type sideEntryFrame struct {
	inventoryStrip
	bad string
}

func (b *sideEntryFrame) Call(_ context.Context, ns, op string, args map[string]any) (any, error) {
	if ns != "screen" || op != "readRegions" || args["sampling"] != "native" {
		return nil, fmt.Errorf("unexpected input")
	}
	b.calls++
	regions := []any{}
	for i, row := range args["regions"].([]any) {
		q := row.(map[string]any)
		pixels := make([]any, 144)
		for j := range pixels {
			v := 0xb29c60
			if i == 4 && b.bad != "covered" {
				v = 0x44c021
			}
			pixels[j] = v
		}
		regions = append(regions, map[string]any{"physicalRegion": map[string]any{"left": q["x"].(int64) * 4 / 3, "top": q["y"].(int64) * 4 / 3, "width": 12, "height": 12}, "image": map[string]any{"width": 12, "height": 12, "encoding": "rgb24-packed", "pixels": pixels}})
	}
	return map[string]any{"regions": regions, "sampling": "native", "frame": map[string]any{"width": 2560, "height": 1440, "capturedAt": "2026-01-01T00:00:00Z", "foreground": map[string]any{"executableName": "PathOfExileSteam.exe", "processId": 42}}}, nil
}
func TestStashSideEntry(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/stash-side-entry")
	pkg, e := scriptpackage.Load(root, "poe2/stash-side-entry")
	if e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{"", "covered", "pid"} {
		b := &sideEntryFrame{bad: bad}
		r, e := New(b)
		if e != nil {
			t.Fatal(e)
		}
		pid := 42
		if bad == "pid" {
			pid = 99
		}
		out, e := r.Run(context.Background(), pkg, map[string]any{"expectedProcessId": pid})
		var v struct{ Votes []int }
		if bad == "pid" && e != nil {
			continue
		}
		if e != nil || b.calls != 1 || json.Unmarshal(out, &v) != nil || len(v.Votes) != 5 || (v.Votes[4] >= 24) != (bad == "") {
			t.Fatal(string(out), e)
		}
	}
}
