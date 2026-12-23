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
	shift       bool
}

func (f *socketFixture) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	f.seq++
	o := snapshotObject{"processId": 7, "capturedAt": fmt.Sprintf("2026-12-22T00:00:00.%03dZ", f.seq), "source": "resident-wgc"}
	path := filepath.Join(f.root, strings.TrimPrefix(id, "poe2/"))
	switch id {
	case "poe2/socketable-shift":
		pkg, e := inputaction.Load(path)
		if e != nil {
			return nil, e
		}
		if e = pkg.ValidateInput(in); e != nil {
			return nil, e
		}
		o["leaseId"] = "key_" + strings.Repeat("a", 32)
		if in["operation"] == "START" {
			f.shift = true
			o["leaseState"] = "ACTIVE"
		} else {
			f.shift = false
			o["leaseState"] = "RELEASED"
			o["releaseReason"] = "EXPLICIT"
		}
	case "poe2/socketable-split-click":
		pkg, e := pointeraction.Load(path)
		if e != nil {
			return nil, e
		}
		if e = pkg.ValidateInput(in); e != nil {
			return nil, e
		}
		if !f.shift || in["x"] != int64(334) || in["y"] != int64(647) {
			return nil, fmt.Errorf("unsafe split")
		}
		f.clicks++
		if f.fault == "split-lost" {
			return nil, fmt.Errorf("lost receipt")
		}
		o["screenX"], o["screenY"] = 445, 862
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
		if strings.HasPrefix(f.fault, "split") {
			o["sections"] = [][]string{{}, {"堆疊數量: 10 / 10", "符文"}}
		}
		if f.fault == "grouped" {
			o["sections"] = [][]string{{}, {"堆疊數量: 1 / 1,000"}}
		}
		if f.fault == "bad-group" {
			o["sections"] = [][]string{{}, {"堆疊數量: 1 / 1,00,0"}}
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
	}{{"ok", "VERIFIED", 1}, {"grouped", "VERIFIED", 1}, {"bad-group", "STACK", 0}, {"split", "SPLIT_REQUESTED", 1}, {"split-lost", "lost receipt", 1}, {"tab", "PANEL", 0}, {"section", "PANEL", 0}, {"stack", "STACK", 0}, {"source", "IDENTITY", 0}, {"dest", "IDENTITY", 1}, {"extra", "BAG_DELTA", 1}, {"no-delta", "BAG_DELTA", 1}, {"lost", "lost receipt", 1}, {"not-empty", "SOURCE_NOT_EMPTY", 1}} {
		t.Run(tc.fault, func(t *testing.T) {
			f := &socketFixture{root: root, fault: tc.fault}
			in := snapshotObject{"expectedProcessId": 7, "modifier": "WIN_AS_CTRL", "confirmation": "WITHDRAW_SOCKETABLE_STACK", "tabIndex": 17, "tabCount": 18, "item": snapshotObject{"row": 7, "column": 5, "section": 1, "name": "測試符文", "fingerprint": strings.Repeat("a", 64), "stackSize": 1, "stackLimit": 10}}
			if tc.fault == "grouped" || tc.fault == "bad-group" {
				in["item"].(snapshotObject)["stackLimit"] = 1000
			}
			if strings.HasPrefix(tc.fault, "split") {
				in["confirmation"] = "OPEN_SOCKETABLE_SPLIT"
				in["item"].(snapshotObject)["stackSize"] = 10
			}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, f, &fixtureReporter{})
			if (err == nil) != (tc.fault == "ok" || tc.fault == "grouped" || tc.fault == "split") || f.shift || !strings.Contains(string(out)+fmt.Sprint(err), tc.want) || tc.clicks != f.clicks {
				t.Fatal(f.clicks, string(out), err)
			}
		})
	}
}

type finishFixture struct {
	*socketFixture
	confirmed, placed int
}

func (f *finishFixture) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	o := snapshotObject{"processId": 7, "capturedAt": fmt.Sprintf("2026-12-22T00:00:00.%03dZ", f.seq+1)}
	switch id {
	case "poe2/socketable-split-view":
		o["state"] = "NINE_ONE"
		if f.fault == "dialog" {
			o["state"] = "UNKNOWN"
		}
	case "poe2/gem-placement":
		o["row"], o["column"], o["highlight"] = 1, 2, f.fault != "no-preview"
	case "poe2/socketable-split-confirm", "poe2/gem-drop":
		pkg, e := pointeraction.Load(filepath.Join(f.root, strings.TrimPrefix(id, "poe2/")))
		if e != nil {
			return nil, e
		}
		if e = pkg.ValidateInput(in); e != nil {
			return nil, e
		}
		if id == "poe2/gem-drop" {
			if in["x"] != int64(1351) || in["y"] != int64(617) {
				return nil, fmt.Errorf("wrong target")
			}
			f.placed++
		} else {
			f.confirmed++
		}
	case "poe2/settled-backpack":
		cells := make([]string, 60)
		for i := range cells {
			cells[i] = "EMPTY"
		}
		cells[0] = "OCCUPIED"
		if f.placed > 0 || f.fault == "occupied" {
			cells[1] = "OCCUPIED"
		}
		o["cells"], o["source"] = cells, "resident-wgc"
	case "poe2/gear-copy", "poe2/snapshot-copy":
		count := "1"
		if id == "poe2/snapshot-copy" {
			count = "9"
			if f.fault == "wrong-left" {
				count = "8"
			}
		}
		detail := "符文"
		if f.fault == "changed" {
			detail = "其他"
		}
		o["status"], o["fields"], o["fingerprint"], o["sections"] = "FRESH", []string{"增幅", "通貨", "測試符文"}, strings.Repeat("b", 64), [][]string{{}, {"堆疊數量: " + count + " / 10", detail}, {"固定效果"}}
		if (count != "1" && f.fault != "lost-hint") || f.fault == "same-hint" {
			o["sections"].([][]string)[2] = []string{"固定效果", "按住 Shift 點擊以分開堆疊"}
		}
		if f.fault == "lost-effect" {
			o["sections"].([][]string)[2] = []string{}
		}
	default:
		return f.socketFixture.Call(ctx, id, in)
	}
	f.seq++
	return json.Marshal(o)
}

func TestSocketableFinish(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, e := Load(filepath.Join(root, "withdraw-socketable"))
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		fault, want       string
		confirmed, placed int
	}{{"ok", "SPLIT_VERIFIED", 1, 1}, {"lost-hint", "CONTENT_CHANGED", 1, 1}, {"lost-effect", "CONTENT_CHANGED", 1, 1}, {"same-hint", "SPLIT_VERIFIED", 1, 1}, {"dialog", "SPLIT_DIALOG", 0, 0}, {"occupied", "BAG_CHANGED", 1, 0}, {"no-preview", "PREVIEW", 1, 0}, {"wrong-left", "STACK", 1, 1}, {"changed", "CONTENT_CHANGED", 1, 1}} {
		t.Run(tc.fault, func(t *testing.T) {
			f := &finishFixture{socketFixture: &socketFixture{root: root, fault: tc.fault}}
			item := snapshotObject{"row": 7, "column": 5, "section": 1, "name": "測試符文", "fingerprint": strings.Repeat("a", 64), "stackSize": 10, "stackLimit": 10}
			cells := make([]any, 60)
			for i := range cells {
				cells[i] = "EMPTY"
			}
			cells[0] = "OCCUPIED"
			opened := snapshotObject{"processId": 7, "item": item, "before": cells, "source": "resident-wgc", "modifier": "WIN_AS_CTRL", "tabIndex": 17, "tabCount": 18, "result": "SPLIT_REQUESTED", "sections": []any{[]any{}, []any{"堆疊數量: 10 / 10", "符文"}, []any{"固定效果", "按住 Shift 點擊以分開堆疊"}}}
			in := snapshotObject{"expectedProcessId": 7, "modifier": "WIN_AS_CTRL", "confirmation": "FINISH_SOCKETABLE_SPLIT", "tabIndex": 17, "tabCount": 18, "item": item, "opened": opened}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, f, &fixtureReporter{})
			if (err == nil) != (tc.fault == "ok" || tc.fault == "same-hint") || !strings.Contains(string(out)+fmt.Sprint(err), tc.want) || f.confirmed != tc.confirmed || f.placed != tc.placed {
				t.Fatal(f.confirmed, f.placed, string(out), err)
			}
		})
	}
}
