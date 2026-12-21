package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"path/filepath"
	"strings"
	"testing"
)

type socketFixture struct {
	root, fault string
	seq, clicks int
}

func (f *socketFixture) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	f.seq++
	o := snapshotObject{"processId": 7, "capturedAt": fmt.Sprintf("2026-12-22T00:00:00.%03dZ", f.seq), "source": "resident-wgc"}
	path := filepath.Join(f.root, strings.TrimPrefix(id, "poe2/"))
	switch id {
	case "poe2/snapshot-panel":
		o["panel"], o["selected"], o["inputMode"], o["layout"], o["section"], o["tabCount"] = "STASH", 17, "KEYBOARD", "SOCKETABLES", 1, 18
		if f.fault == "section" {
			o["section"] = 2
		}
		if f.fault == "tab" {
			o["selected"] = 16
		}
	case "poe2/stash-special":
		o["checked"], o["measurement"], o["candidates"] = 67, "FIXED_SLOTS", []any{}
		if f.clicks == 0 || f.fault == "not-empty" {
			o["candidates"] = []snapshotObject{{"row": 7, "column": 5, "state": "OCCUPIED", "x": 445, "y": 862}}
		}
	case "poe2/settled-backpack":
		cells := make([]string, 60)
		for i := range cells {
			cells[i] = "EMPTY"
		}
		if f.clicks == 1 && f.fault != "no-delta" {
			cells[14] = "OCCUPIED"
		}
		if f.clicks == 1 && f.fault == "extra" {
			cells[16] = "OCCUPIED"
		}
		o["cells"] = cells
	case "poe2/inventory-move", "poe2/stash-move", "poe2/socketable-quick-click":
		pkg, e := pointeraction.Load(path)
		if e != nil {
			return nil, e
		}
		if e = pkg.ValidateInput(in); e != nil {
			return nil, e
		}
		if id == "poe2/socketable-quick-click" {
			if f.clicks != 0 || in["modifier"] != "WIN_AS_CTRL" || in["x"] != int64(445) || in["y"] != int64(862) {
				return nil, fmt.Errorf("bad click %v", in)
			}
			f.clicks++
			if f.fault == "lost" {
				return nil, fmt.Errorf("lost receipt")
			}
			o["screenX"], o["screenY"], o["ctrlVerified"], o["released"], o["modifier"] = 445, 862, true, true, "WIN_AS_CTRL"
		}
	case "poe2/snapshot-copy", "poe2/gear-copy":
		pkg, e := inputaction.Load(path)
		if e != nil {
			return nil, e
		}
		if e = pkg.ValidateInput(in); e != nil {
			return nil, e
		}
		if id == "poe2/gear-copy" && (in["x"] != int64(1871) || in["y"] != int64(893)) {
			return nil, fmt.Errorf("wrong observed destination")
		}
		o["status"], o["fields"], o["fingerprint"], o["sections"] = "FRESH", []string{"增幅", "通貨", "測試符文"}, strings.Repeat("a", 64), [][]string{{}, {"堆疊數量: 1 / 10", "符文"}}
		if f.fault == "source" || f.clicks == 1 && f.fault == "dest" {
			o["fingerprint"] = strings.Repeat("b", 64)
		}
		if f.fault == "stack" {
			o["sections"] = [][]string{{}, {"堆疊數量: 2 / 10"}}
		}
	default:
		return nil, fmt.Errorf("unexpected child %s", id)
	}
	return json.Marshal(o)
}

func TestPoE2SocketableStack(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, e := Load(filepath.Join(root, "withdraw-socketable"))
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		fault, want string
		clicks      int
	}{{"ok", "VERIFIED", 1}, {"tab", "PANEL", 0}, {"section", "PANEL", 0}, {"stack", "STACK", 0}, {"source", "IDENTITY", 0}, {"dest", "IDENTITY", 1}, {"extra", "BAG_DELTA", 1}, {"no-delta", "BAG_DELTA", 1}, {"lost", "lost receipt", 1}, {"not-empty", "SOURCE_NOT_EMPTY", 1}} {
		t.Run(tc.fault, func(t *testing.T) {
			f := &socketFixture{root: root, fault: tc.fault}
			in := snapshotObject{"expectedProcessId": 7, "modifier": "WIN_AS_CTRL", "confirmation": "WITHDRAW_SOCKETABLE_STACK", "tabIndex": 17, "tabCount": 18, "item": snapshotObject{"row": 7, "column": 5, "section": 1, "name": "測試符文", "fingerprint": strings.Repeat("a", 64), "stackSize": 1, "stackLimit": 10}}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, f, &fixtureReporter{})
			if (err == nil) != (tc.fault == "ok") || !strings.Contains(string(out)+fmt.Sprint(err), tc.want) || tc.clicks != f.clicks {
				t.Fatal(f.clicks, string(out), err)
			}
		})
	}
}
