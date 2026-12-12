package scriptrunner

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

type inventoryStrip struct {
	pixels []any
	width  int64
	calls  int
}

func (b *inventoryStrip) BlobPath(context.Context, map[string]any) (string, error) {
	return "", errors.New("unexpected file")
}
func (b *inventoryStrip) RecordNative(context.Context, NativeRecord) error {
	return errors.New("unexpected native call")
}
func (b *inventoryStrip) Call(_ context.Context, ns, op string, args map[string]any) (any, error) {
	b.calls++
	if ns != "screen" || op != "readRegion" || args["sampling"] != "native" || args["x"] != int64(1269) || args["y"] != int64(798) || args["w"] != int64(636) || args["h"] != int64(57) {
		return nil, errors.New("unexpected screen request")
	}
	return map[string]any{
		"frame":    map[string]any{"width": b.width, "height": 1440, "capturedAt": "2026-01-01T00:00:00Z", "foreground": map[string]any{"executableName": "PathOfExileSteam.exe", "processId": 7}},
		"sampling": "native", "physicalRegion": map[string]any{"left": 1692, "top": 1064, "width": 848, "height": 76},
		"image": map[string]any{"width": 848, "height": 76, "encoding": "rgb24-packed", "pixels": b.pixels},
	}, nil
}

func TestPoE2BottomRow(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/bottom-row")
	pkg, err := scriptpackage.Load(root, "poe2/bottom-row")
	if err != nil {
		t.Fatal(err)
	}
	pixels := make([]any, 64448)
	for i := range pixels {
		pixels[i] = int64(0)
	}
	for x := range 848 {
		pixels[74*848+x] = int64(0x604b30)
	}
	for i, x := range []int{39, 109, 179, 250, 320, 390, 460, 530, 601, 671, 741, 811} {
		for n := range 400 {
			p := 0x0d0d0d
			switch i {
			case 0:
				p = 0x0c0c48
				if n < 90 {
					p = 0xeeeedd
				} else if n < 140 {
					p = 0xf0a040
				} else if n < 205 {
					p = 0x888888
				}
			case 1:
				p = 0x0c0c48
				if n < 30 {
					p = 0xffffff
				} else if n < 140 {
					p = 0x239aff
				}
			case 2:
				p = 0x084408
				if n < 30 {
					p = 0xffffff
				} else if n < 120 {
					p = 0xed6730
				}
			default:
				if n < 40 {
					p = 0
				} else if n < 290 {
					p = 0x161616
				}
			}
			pixels[(9+n/20*3)*848+x-30+n%20*3] = int64(p)
		}
	}
	broker := &inventoryStrip{pixels: pixels, width: 2560}
	r, err := New(broker)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		broker.calls = 0
		out, err := r.Run(context.Background(), pkg, map[string]any{})
		if err != nil || broker.calls != 1 {
			t.Fatalf("calls=%d err=%v", broker.calls, err)
		}
		var row struct {
			Cells     []string
			Highlight int
		}
		if err := json.Unmarshal(out, &row); err != nil {
			t.Fatal(err)
		}
		if len(row.Cells) != 12 || row.Cells[0] != want || (want == "GEM" && (row.Highlight != 3 || row.Cells[1] != "SHARD" || row.Cells[2] != "SCROLL" || row.Cells[11] != "EMPTY")) {
			t.Fatalf("got %s", out)
		}
	}
	check("GEM")
	for i := range 848 {
		pixels[74*848+i] = int64(0)
	}
	check("UNKNOWN")
	broker.width = 1920
	if _, err := r.Run(context.Background(), pkg, map[string]any{}); err == nil {
		t.Fatal("unsupported profile accepted")
	}
}
