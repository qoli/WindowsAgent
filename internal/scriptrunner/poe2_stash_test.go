package scriptrunner

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

type stashBroker struct {
	inventoryStrip
	layout, bad string
	pixel       func(int, int) int
}

func (b *stashBroker) Call(_ context.Context, ns, op string, args map[string]any) (any, error) {
	if ns != "screen" || op != "readRegion" || args["x"] != int64(15) || args["w"] != int64(636) || args["h"] != int64(3) || args["sampling"] != "native" || b.calls >= 13 {
		return nil, fmt.Errorf("bad request %v", args)
	}
	top := int(args["y"].(int64)) * 4 / 3
	b.calls++
	pid := 7
	if b.bad == "pid" && b.calls > 1 {
		pid++
	}
	pixels := make([]any, 848*4)
	for n := range pixels {
		x, y := 20+n%848, top+n/848
		v := 0x141414
		switch {
		case b.pixel != nil:
			v = b.pixel(x, y)
		case top == 88 && b.bad != "header":
			v = 0xffdf80
		case b.bad == "flat":
			v = 0x505050
		case b.bad == "dark" && top == 224:
			v = 0
		case b.bad == "geometry":
			v = 0
		case b.layout == "CURRENCY":
			if y == 832 {
				v = 0xcca855
			} else if y == 834 {
				v = 0
			} else if top == 224 && x < 68 {
				v = 0xffffff
			} else if top == 224 && x < 84 {
				v = 0x050565
			} else if top < 800 {
				v = 0x303040
			} else if x%5 == 0 {
				v = 0x080808
			}
		case b.layout == "GEMS_FIRST_ROW" && (x-39)%64 == 0:
			v = 0x806050
		case b.layout != "GEMS_FIRST_ROW" && ((x-22)%70 == 0 || b.layout != "NORMAL" && (x-22)%35 == 0):
			v = 0x806050
		case x < 86 && top == 200:
			v = 0x050560
		case x%5 == 0:
			v = 0x080808
		}
		pixels[n] = int64(v)
	}
	if b.bad == "pixels" {
		pixels = pixels[1:]
	}
	return map[string]any{
		"frame":    map[string]any{"width": 2560, "height": 1440, "capturedAt": fmt.Sprintf("2026-01-01T00:00:%02dZ", b.calls), "foreground": map[string]any{"processId": pid, "executableName": "PathOfExileSteam.exe"}},
		"sampling": "native", "physicalRegion": map[string]any{"left": 20, "top": top, "width": 848, "height": 4},
		"image": map[string]any{"width": 848, "height": 4, "encoding": "rgb24-packed", "pixels": pixels}}, nil
}

type stashSlot struct {
	Row, Column, X, Y int
	State             string
}

func readStash(t *testing.T, b *stashBroker) ([]stashSlot, error) {
	t.Helper()
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/stash-grid")
	pkg, err := scriptpackage.Load(root, "poe2/stash-grid")
	if err != nil {
		t.Fatal(err)
	}
	r, err := New(b)
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Run(context.Background(), pkg, map[string]any{"layout": b.layout})
	if err != nil {
		return nil, err
	}
	var result struct{ Cells []stashSlot }
	err = json.Unmarshal(out, &result)
	return result.Cells, err
}

func TestPoE2StashGrid(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	move, err := pointeraction.Load(filepath.Join(root, "stash-move"))
	if err != nil {
		t.Fatal(err)
	}
	copyPkg, err := inputaction.Load(filepath.Join(root, "stash-copy"))
	if err != nil {
		t.Fatal(err)
	}
	if copyPkg.ValidateInput(map[string]any{"expectedProcessId": 7, "x": 440, "y": 1136, "modifier": "CTRL"}) == nil {
		t.Fatal("copy allowed outside grid")
	}
	for layout, n := range map[string]int{"CURRENCY": 51, "GEMS_FIRST_ROW": 12, "NORMAL": 144, "QUAD_TOP": 288, "QUAD_BOTTOM": 288} {
		t.Run(layout, func(t *testing.T) {
			cells, err := readStash(t, &stashBroker{layout: layout})
			if err != nil || len(cells) != n {
				t.Fatalf("cells %d err %v", len(cells), err)
			}
			for i, c := range cells {
				in := map[string]any{"expectedProcessId": 7, "x": c.X, "y": c.Y}
				if err := move.ValidateInput(in); err != nil {
					t.Fatalf("unreachable slot %+v: %v", c, err)
				}
				in["modifier"] = "CTRL"
				if err := copyPkg.ValidateInput(in); err != nil {
					t.Fatalf("uncopyable slot %+v: %v", c, err)
				}
				want := "EMPTY"
				if i == 0 && (layout == "NORMAL" || layout == "CURRENCY") {
					want = "OCCUPIED"
				}
				if c.State != want {
					t.Fatalf("slot %d: %+v", i, c)
				}
			}
			for _, bad := range []string{"header", "geometry", "flat", "pid", "pixels"} {
				if _, err := readStash(t, &stashBroker{layout: layout, bad: bad}); err == nil {
					t.Fatal("accepted", bad)
				}
			}
		})
	}
}

func TestPoE2ObscuredStashCurrency(t *testing.T) {
	slots, err := readStash(t, &stashBroker{layout: "CURRENCY", bad: "dark"})
	if err != nil || slots[0].State != "UNKNOWN" {
		t.Fatalf("dark slots treated as known: %v", err)
	}
}
