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
	b.calls++
	if ns != "screen" || op != "readRegions" || b.calls != 1 {
		return nil, fmt.Errorf("expected one batch, got %s.%s call %d", ns, op, b.calls)
	}
	result, _, err := nativeBatch(args, b.bad, func(x, y, top int) int {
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
		case x == 863:
			v = 0
		case b.layout == "CURRENCY":
			if top == 236 {
				v = currencyInterior(x - 22)
			} else if top == 224 && x < 68 {
				v = 0xffffff
			} else if top == 224 && x < 84 {
				v = 0x050565
			} else if top < 800 {
				v = 0x303040
			} else if x%5 == 0 {
				v = 0x080808
			}
		case b.layout == "GEMS_FIRST_ROW" && top == 212:
			v = gemIcon(x)
		case b.layout != "GEMS_FIRST_ROW" && ((x-22)%70 == 0 || b.layout != "NORMAL" && (x-22)%35 == 0):
			v = 0x806050
		case x < 86 && top == 200:
			v = 0x050560
		case x%5 == 0:
			v = 0x080808
		}
		return v
	})
	return result, err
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
	var result struct {
		Cells              []stashSlot
		Times              []string
		GemContinuationRow int
	}
	err = json.Unmarshal(out, &result)
	if err == nil && (len(result.Times) != 1 || b.calls != 1) {
		t.Fatal("expected exactly one source frame", result.Times, b.calls)
	}
	if err == nil && b.layout == "GEMS_VISIBLE" {
		wrap := 0
		for i := 12; i < len(result.Cells); i += 12 {
			if result.Cells[i].Y-result.Cells[i-12].Y == 64 {
				wrap = i/12 + 1
			}
		}
		if result.GemContinuationRow != wrap {
			t.Fatalf("reported continuation %d, measured %d", result.GemContinuationRow, wrap)
		}
	}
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
			for _, bad := range []string{"header", "geometry", "flat", "pid", "pixels", "width", "exe", "box", "short", "reordered"} {
				if (bad == "geometry" || bad == "flat") && (layout == "NORMAL" || layout == "QUAD_TOP" || layout == "QUAD_BOTTOM") {
					raw, e := readStash(t, &stashBroker{layout: layout, bad: bad})
					if e != nil || len(raw) != n {
						t.Fatal(e)
					}
					for _, v := range raw {
						if v.State != "UNKNOWN" {
							t.Fatal(v)
						}
					}
					continue
				}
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

func TestPoE2GemRowsWithContinuation(t *testing.T) {
	// The second line has no level heading. Exercise every legal position
	// for it, including the final visible row and a full last column.
	for wrap := 2; wrap <= 7; wrap++ {
		t.Run(fmt.Sprint(wrap), func(t *testing.T) {
			bands := map[int]int{}
			for row := 1; row <= 7; row++ {
				y := 322 + (row-1)*107
				if row >= wrap {
					y -= 43
				}
				count := 2
				if row == wrap-1 {
					count = 12
				} else if row == wrap {
					count = 5
				}
				bands[(y-2)/4*4] = count
			}
			b := &stashBroker{layout: "GEMS_VISIBLE", pixel: func(x, y int) int {
				if y == 88 {
					return 0xffdf80
				}
				if y >= 212 && y < 216 {
					return gemIcon(x)
				}
				if n := bands[y/4*4]; n > 0 {

					if x >= 42 && x < 40+n*64 {
						return 0x050560
					}
				}
				if bands[y/4*4] == 0 {
					return 0x555555
				}
				if x%5 == 0 {
					return 0x080808
				}
				return 0x141414
			}}
			cells, err := readStash(t, b)
			if err != nil || len(cells) != 84 {
				t.Fatalf("visible rows: %d, %v", len(cells), err)
			}
			for i, c := range cells {
				want := "EMPTY"
				if c.Column <= bands[(c.Y-2)/4*4] {
					want = "OCCUPIED"
				}
				pitch := 107
				if c.Row == wrap {
					pitch = 64
				}
				if c.Row != i/12+1 || c.Column != i%12+1 || c.X != 72+64*(i%12) || c.State != want ||
					bands[(c.Y-2)/4*4] == 0 || i >= 12 && c.Y-cells[i-12].Y != pitch {
					t.Fatalf("bad cell %d: %+v want %s", i, c, want)
				}
			}
			// Two sets of dividers for the same row are not a license to
			// pick whichever one happens to match the expected count.
			bands[(322+(wrap-1)*107-2)/4*4] = 2
			b.calls = 0
			if _, err = readStash(t, b); err == nil {
				t.Fatal("accepted competing gem rails")
			}
		})
	}
}

func gemIcon(x int) int {
	for _, cx := range []int{84, 285, 484, 684} {
		if x >= cx-7 && x < cx+7 {
			return 0xdbc999
		}
	}
	return 0x333333
}
