package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

// Use the existing synthetic board, but reverse the direction of transfer.
type returnItemUI struct {
	*cleanupUI
	previews int
}

func (u *returnItemUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	switch id {
	case "poe2/inventory-grid":
		if u.fault == "final-change" && u.bagReads == 4 {
			u.bag[58] = 2
		}
	case "poe2/return-item-highlight":
		if err := u.observe[id].ValidateInputs(in); err != nil {
			return nil, err
		}
		ok := u.fault != "interior"
		if in["layout"] != "BACKPACK" {
			u.previews++
			if u.fault == "cancel-held" {
				u.cancel()
				return nil, ctx.Err()
			}
			ok = u.clicks == 1 && !(u.fault == "red" && u.previews == 2)
		}
		return json.Marshal(snapshotObject{"source": "resident-wgc", "processId": 7, "capturedAt": u.stamp(), "matches": ok})
	case "poe2/return-item-aim", "poe2/return-item-click":
		if err := u.move[id].ValidateInput(in); err != nil {
			return nil, err
		}
		if in["expectedProcessId"] != int64(7) {
			return nil, errors.New("missing PID")
		}
		x, y := int(in["x"].(int64)), int(in["y"].(int64))
		if id == "poe2/return-item-aim" {
			u.x, u.y = x, y
			return json.RawMessage("{}"), nil
		}
		u.clicks++
		switch u.clicks {
		case 1:
			if x != 1298 || y != 617 || u.x != 1731 || u.y != 823 {
				return nil, errors.New("wrong origin")
			}
			if u.fault == "pick-error" {
				return nil, errors.New("pickup uncertain")
			}
			if u.fault != "ignored" {
				u.bag = [60]int{}
			}
			if u.fault == "late-occupied" {
				u.items[0].gone = false
			}
		case 2:
			if x*4/3 != u.x || y*4/3 != u.y || u.previews != 2 || x != map[int]int{12: 227, 24: 122}[u.n] || y != 441 {
				return nil, fmt.Errorf("wrong target %d %d", x, y)
			}
			if u.fault == "place-error" {
				return nil, errors.New("placement uncertain")
			}
			if u.fault != "missing" {
				u.items[0].gone = false
			}
			if u.fault == "wrong-bag" {
				u.bag[8] = 2
			}
		default:
			return nil, errors.New("replayed")
		}
		return json.RawMessage("{}"), nil
	case "poe2/gear-copy":
		if u.clicks == 2 && u.fault == "wrong-fingerprint" {
			copy := u.readGear()
			copy["fingerprint"] = cleanupHash(3)
			return json.Marshal(copy)
		}
	}
	return u.cleanupUI.Call(ctx, id, in)
}

func TestPoE2ReturnItem(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	p := loadCleanup(t)
	var err error
	p.main, err = Load(filepath.Join(root, "return-item"))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"return-item-click", "return-item-aim"} {
		p.move["poe2/"+id], err = pointeraction.Load(filepath.Join(root, id))
		if err != nil {
			t.Fatal(err)
		}
	}
	p.observe["poe2/return-item-highlight"], err = scriptpackage.Load(filepath.Join(root, "return-item-highlight"), "poe2/return-item-highlight")
	if err != nil {
		t.Fatal(err)
	}
	for _, layout := range []string{"NORMAL", "QUAD"} {
		for _, tc := range []struct {
			fault, want string
			clicks      int
		}{
			{"preview", "PLANNED", 0},
			{"ok", "VERIFIED", 2},
			{"tab", "RETURN_PAGE", 0},
			{"tab-count", "RETURN_PAGE", 0},
			{"pid", "RETURN_STALE", 0},
			{"stale-row", "RETURN_STALE", 0},
			{"geometry", "RETURN_GEOMETRY", 0},
			{"missing-approval", "schema", 0},
			{"future", "RETURN_STALE", 0}, {"price", "RETURN_UNSUPPORTED", 0}, {"missing-source", "RETURN_SOURCE", 0},
			{"bounds", "RETURN_BOUNDS", 0},
			{"wrong", "RETURN_IDENTITY", 0},
			{"no-update", "RETURN_IDENTITY", 0},
			{"occupied", "RETURN_VACANCY", 0},
			{"unknown", "RETURN_VACANCY", 0},
			{"interior", "RETURN_ORIGIN", 0},
			{"board", "RETURN_CHANGED", 0},
			{"cancel-held", "cancel", 1}, {"pick-error", "pickup uncertain", 1},
			{"ignored", "RETURN_PICK_DELTA", 1},
			{"late-occupied", "RETURN_PICK_DELTA", 1},
			{"post-tab", "RETURN_PAGE", 1},
			{"red", "RETURN_PREVIEW", 1},
			{"final-change", "RETURN_FINAL_DELTA", 2}, {"place-error", "placement uncertain", 2},
			{"missing", "RETURN_PLACE_DELTA", 2},
			{"wrong-bag", "RETURN_PLACE_DELTA", 2},
			{"wrong-fingerprint", "RETURN_IDENTITY", 2},
			{"extent", "RETURN_FOOTPRINT", 2},
			{"bag-changed", "RETURN_PLACE_DELTA", 2},
		} {
			t.Run(layout+"/"+tc.fault, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				u := &returnItemUI{cleanupUI: cleanupFixture(p, layout, tc.fault, cancel)}
				u.bag[0], u.bag[1], u.bag[12], u.bag[13] = 1, 1, 1, 1
				col := 4
				if tc.fault == "unknown" {
					col = 2
				}
				u.items = []cleanupPiece{{row: u.n / 2, col: col, w: 2, h: 2, gone: tc.fault != "occupied" && tc.fault != "unknown"}}
				in := snapshotObject{"expectedProcessId": 7, "tabIndex": 2, "tabCount": 5, "layout": layout, "row": u.n / 2, "column": col, "inventoryRow": 1, "inventoryColumn": 1, "width": 2, "height": 2, "fingerprint": cleanupHash(1), "modifier": "WIN_AS_CTRL", "mode": "APPLY", "reviewedAt": "1970-01-01T00:00:01Z", "confirmation": "RETURN_ONE_TO_STASH"}
				switch tc.fault {
				case "preview":
					in["mode"] = "PREVIEW"
					delete(in, "confirmation")
					delete(in, "reviewedAt")
				case "missing-approval":
					delete(in, "confirmation")
				case "bounds":
					in["column"] = u.n
				case "unknown":
					// Only the last row of the requested rectangle contains an
					// ambiguous cell. All the other target slots are empty.
					u.items[0].row = u.n/2 + 1
					u.items[0].w, u.items[0].h = 1, 1
				case "future":
					in["reviewedAt"] = "2099-01-01T00:00:00Z"
				case "missing-source":
					u.bag[13] = 0
				case "wrong":
					in["fingerprint"] = cleanupHash(2)
				}
				rep := &fixtureReporter{}
				out, err := (Runner{Sleep: immediateSleep}).Run(ctx, p.main, in, u, rep)
				if u.clicks != tc.clicks || !strings.Contains(fmt.Sprint(string(out), err), tc.want) || (err == nil) != (tc.fault == "ok" || tc.fault == "preview") {
					t.Fatalf("clicks=%d output=%s err=%v", u.clicks, out, err)
				}
				if tc.clicks > 0 && !strings.Contains(fmt.Sprintf("%s", rep.payloads), "PICK_PENDING") {
					t.Fatalf("missing pickup evidence: %s", rep.payloads)
				}
				if tc.clicks == 2 && !strings.Contains(fmt.Sprintf("%s", rep.payloads), "PLACE_PENDING") {
					t.Fatal("missing placement evidence")
				}
			})
		}
	}
}

// The quick route must never enter a held-item phase, even after a lost receipt.
type quickReturnUI struct {
	*returnItemUI
	manual int
}

func (u *quickReturnUI) moveQuick() {
	for i, v := range u.bag {
		if v == 1 {
			u.bag[i] = 0
		}
	}
	if u.fault != "affinity" {
		u.items[0].gone = false
	}
	switch u.fault {
	case "other-bag":
		u.bag[59] = 0
	case "partial":
		u.items[0].h--
	case "split":
		u.items[0].w = 1
		u.items = append(u.items, cleanupPiece{row: 1, col: 10, w: 1, h: 4})
	}
}

func (u *quickReturnUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	switch id {
	case "poe2/return-item-aim", "poe2/return-item-click", "poe2/vendor-quick-click":
		u.manual++
		return nil, errors.New("unexpected gesture")
	case "poe2/return-item-quick-click":
		if err := u.move[id].ValidateInput(in); err != nil {
			return nil, err
		}
		if u.clicks != 0 || u.previews != 0 || u.copies != 1 || u.underCursor() != 1 || in["expectedProcessId"] != int64(7) || in["x"] != int64(u.x) || in["y"] != int64(u.y) || in["modifier"] != "WIN_AS_CTRL" {
			return nil, errors.New("unsafe quick click")
		}
		u.clicks++
		if u.fault != "ignored" && u.fault != "slow" {
			u.moveQuick()
		}
		if u.fault == "lost" {
			return nil, errors.New("receipt lost")
		}
		if u.fault == "cancel-quick" {
			u.cancel()
			return nil, ctx.Err()
		}
		return json.Marshal(snapshotObject{"ctrlVerified": true, "released": u.fault != "uncertain-release", "modifier": in["modifier"], "screenX": u.x, "screenY": u.y})
	case "poe2/inventory-grid":
		if u.fault == "slow" && u.bagReads == 2 {
			u.moveQuick()
		}
	case "poe2/gear-copy":
		if u.clicks == 1 && u.fault == "wrong-fingerprint" {
			item := u.readGear()
			item["fingerprint"] = cleanupHash(3)
			return json.Marshal(item)
		}
	}
	return u.returnItemUI.Call(ctx, id, in)
}

func TestPoE2ReturnItemQuick(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	p := loadCleanup(t)
	var err error
	p.main, err = Load(filepath.Join(root, "return-item"))
	if err != nil {
		t.Fatal(err)
	}
	p.move["poe2/return-item-quick-click"], err = pointeraction.Load(filepath.Join(root, "return-item-quick-click"))
	if err != nil {
		t.Fatal(err)
	}
	p.observe["poe2/return-item-highlight"], err = scriptpackage.Load(filepath.Join(root, "return-item-highlight"), "poe2/return-item-highlight")
	if err != nil {
		t.Fatal(err)
	}
	for _, layout := range []string{"NORMAL", "QUAD"} {
		for _, tc := range []struct {
			fault, want string
			clicks      int
		}{
			{"protected", "VERIFIED", 1}, {"slow", "VERIFIED", 1}, {"tab", "RETURN_PAGE", 0},
			{"missing-approval", "schema", 0}, {"pin", "schema", 0}, {"review", "schema", 0},
			{"interior", "RETURN_ORIGIN", 0}, {"missing-source", "RETURN_SOURCE", 0}, {"full", "RETURN_VACANCY", 0},
			{"wrong", "RETURN_IDENTITY", 0}, {"price", "RETURN_UNSUPPORTED", 0}, {"stale-row", "RETURN_STALE", 0},
			{"ignored", "RETURN_BAG_DELTA", 1}, {"other-bag", "RETURN_BAG_DELTA", 1},
			{"affinity", "RETURN_STASH_DELTA", 1}, {"partial", "RETURN_STASH_DELTA", 1}, {"split", "RETURN_STASH_DELTA", 1},
			{"extra-removal", "RETURN_STASH_DELTA", 1}, {"unknown", "RETURN_STASH_DELTA", 1},
			{"lost", "receipt lost", 1}, {"cancel-quick", "cancel", 1}, {"uncertain-release", "RETURN_GESTURE", 1},
			{"post-tab", "RETURN_PAGE", 1}, {"wrong-fingerprint", "RETURN_IDENTITY", 1},
		} {
			t.Run(layout+"/"+tc.fault, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				u := &quickReturnUI{returnItemUI: &returnItemUI{cleanupUI: cleanupFixture(p, layout, tc.fault, cancel)}}
				u.items = []cleanupPiece{{row: u.n / 2, col: 4, w: 2, h: 4, gone: true}}
				u.bag = [60]int{}
				for j := 0; j < 4; j++ {
					u.bag[12*j+2] = 1
					u.bag[12*j+3] = 1
				}
				u.bag[58], u.bag[59] = 2, 3
				in := snapshotObject{"expectedProcessId": 7, "tabIndex": 2, "tabCount": 5, "layout": layout, "inventoryRow": 1, "inventoryColumn": 3, "width": 2, "height": 4, "fingerprint": cleanupHash(1), "modifier": "WIN_AS_CTRL", "mode": "QUICK", "confirmation": "RETURN_ONE_TO_STASH"}
				switch tc.fault {
				case "missing-approval":
					delete(in, "confirmation")
				case "pin":
					in["row"] = 2
				case "review":
					in["reviewedAt"] = "2000-01-01T00:00:00Z"
				case "missing-source":
					u.bag[39] = 0
				case "wrong":
					in["fingerprint"] = cleanupHash(2)
				case "unknown":
					u.items[0].col = 2
				case "full":
					for j := 1; j <= u.n; j += 2 {
						u.items = append(u.items, cleanupPiece{row: 1, col: j, w: 1, h: u.n})
					}
				}
				rep := &fixtureReporter{}
				out, err := (Runner{Sleep: immediateSleep}).Run(ctx, p.main, in, u, rep)
				valid := tc.want == "VERIFIED"
				if u.manual != 0 || u.previews != 0 || u.clicks != tc.clicks || !strings.Contains(fmt.Sprint(string(out), err), tc.want) || (err == nil) != valid {
					t.Fatalf("clicks=%d output=%s err=%v", u.clicks, out, err)
				}
				var phases []string
				for _, raw := range rep.payloads {
					var payload snapshotObject
					if err := json.Unmarshal(raw, &payload); err != nil {
						t.Fatal(err)
					}
					phase := payload["phase"].(string)
					phases = append(phases, phase)
					if phase == "QUICK_CHECK" || phase == "QUICK_PENDING" {
						if payload["row"] != nil || payload["column"] != nil {
							t.Fatal("predicted destination")
						}
					}
				}
				if u.clicks > 0 && (len(phases) < 2 || phases[1] != "QUICK_PENDING") {
					t.Fatalf("missing pending event %v", phases)
				}
				if valid {
					var obj snapshotObject
					if err := json.Unmarshal(out, &obj); err != nil {
						t.Fatal(err)
					}
					wantSweeps := 2
					if tc.fault == "slow" {
						wantSweeps++
					}
					if obj["row"] != float64(u.n/2) || obj["column"] != float64(4) || u.copies != 2 || u.grids != wantSweeps || u.bagReads != wantSweeps || u.bag[58] != 2 || u.bag[59] != 3 || strings.Join(phases, ",") != "QUICK_CHECK,QUICK_PENDING,QUICK_MOVED,VERIFIED" {
						t.Fatalf("unexpected observations %v %d %d %v", obj, u.copies, u.grids, phases)
					}
				}
			})
		}
	}
}
