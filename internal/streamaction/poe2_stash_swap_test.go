package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

type swapReporter struct {
	fixtureReporter
	ui *swapUI
}

func (r *swapReporter) Emit(ctx context.Context, typ string, payload json.RawMessage) (eventstream.Event, error) {
	event, err := r.fixtureReporter.Emit(ctx, typ, payload)
	if (r.ui.fault == "journal-pick" && strings.Contains(string(payload), "PICK_PENDING")) ||
		(r.ui.fault == "journal-place" && strings.Contains(string(payload), "PLACE_PENDING")) {
		r.ui.now = r.ui.now.Add(1501 * time.Millisecond)
	}
	return event, err
}

type swapUI struct {
	lastCall string
	*cleanupUI
	held, row, col, previews int
	old                      []cleanupPiece
	lag, reads               int
}

func (u *swapUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if id == "poe2/stash-swap-pick" && u.lastCall != "poe2/gear-copy" || id == "poe2/return-item-click" && u.lastCall != "poe2/return-item-highlight" {
		return nil, fmt.Errorf("intervening action: %s", u.lastCall)
	}
	u.lastCall = id
	switch id {
	case "poe2/snapshot-panel":
		if u.x != 440 || u.y != 1136 {
			return nil, fmt.Errorf("panel obscured at %d,%d", u.x, u.y)
		}
		if u.fault == "slow-panel" {
			u.now = u.now.Add(2 * time.Second)
		}
		if u.fault == "held-tab" && u.previews == 1 {
			u.fault = "tab"
		}
		if u.fault == "late-tab" && u.grids == 2 && u.clicks == 0 {
			u.fault = "tab"
		}
	case "poe2/stash-grid":
		if u.clicks > 0 && in["layout"] != "QUAD_BOTTOM" {
			u.reads++
		}
		if u.lag > 0 {
			if in["layout"] != "QUAD_TOP" {
				u.lag--
			}
			items := u.items
			u.items = u.old
			out, err := u.cleanupUI.Call(ctx, id, in)
			u.items = items
			return out, err
		}
		if strings.HasPrefix(u.fault, "raw-") {
			out, err := u.cleanupUI.Call(ctx, id, in)
			if err != nil {
				return nil, err
			}
			var g snapshotObject
			if err := json.Unmarshal(out, &g); err != nil {
				return nil, err
			}
			raw := []byte(g["states"].(string))
			start := 0
			if in["layout"] == "QUAD_BOTTOM" {
				start = 12 * u.n
			}
			mark := func(idx int, b byte) {
				if idx >= start && idx < start+len(raw) {
					raw[idx-start] = b
				}
			}
			switch u.fault {
			case "raw-dense":
				// Replace the generic cleanup fixture's interior anomaly with
				// six low-chroma origins, keeping their real logical ownership.
				for j, v := range raw {
					if v == 'U' {
						raw[j] = 'O'
					}
				}
				for _, idx := range []int{2, 5, 9, 15, 17, 21} {
					q := u.items[idx]
					if !q.gone {
						mark((q.row-1)*u.n+q.col-1, 'U')
					}
				}
			case "raw-empty":
				mark(u.n*u.n-1, 'U')
			case "raw-drift":
				if u.clicks == 1 {
					mark(6, 'U')
				}
			case "raw-stable", "raw-clear":
				if u.clicks == 0 || u.fault == "raw-stable" {
					mark(6, 'U')
				}
			case "raw-land", "raw-wrong", "raw-final":
				if (u.clicks >= 2 && u.clicks <= 4) && (u.fault != "raw-final" || u.copies == 1) {
					mark(u.n*u.n-1, 'U')
				}
			case "raw-vacated":
				if u.clicks == 1 {
					mark((u.n/2-1)*u.n+3, 'U')
				}
			}
			g["states"] = string(raw)
			return json.Marshal(g)
		}
	case "poe2/gear-copy":
		if u.fault == "boundary" {
			u.now = u.now.Add(1500 * time.Millisecond)
		}
		if u.fault == "expired-pick" {
			u.now = u.now.Add(1501 * time.Millisecond)
		}
		if u.fault == "unknown-nocopy" {
			return json.RawMessage(`{"status":"NO_UPDATE"}`), nil
		}
		if u.fault == "unknown-wrong" && u.copies == 0 {
			out := u.readGear()
			out["fingerprint"] = cleanupHash(4)
			return json.Marshal(out)
		}
		if (u.fault == "wrong-after" || u.fault == "raw-wrong") && u.clicks == 2 {
			out := u.readGear()
			out["fingerprint"] = cleanupHash(3)
			return json.Marshal(out)
		}
	case "poe2/stash-footprint":
		if u.fault == "final-origin" && u.grids == 2 && u.clicks == 0 {
			u.fault = "extent"
		}
		if u.fault == "unknown-ambiguous" && in["row"] == int64(u.n/2+1) {
			return json.Marshal(snapshotObject{"processId": 7, "capturedAt": u.stamp(), "width": 2, "height": 2})
		}
		if u.fault == "unknown-missing" {
			return json.Marshal(snapshotObject{"processId": 7, "capturedAt": u.stamp(), "width": 0, "height": 0, "issue": "NO_HIGHLIGHT"})
		}
		if u.underCursor() == 0 {
			if err := u.observe[id].ValidateInputs(in); err != nil {
				return nil, err
			}
			issue := "NO_HIGHLIGHT"
			if u.fault == "cursor" {
				issue = "LEFT_GUARD"
			}
			return json.Marshal(snapshotObject{"processId": 7, "capturedAt": u.stamp(), "width": 0, "height": 0, "issue": issue})
		}
	case "poe2/return-item-highlight":
		if err := u.observe[id].ValidateInputs(in); err != nil {
			return nil, err
		}
		if u.fault == "cancel-held" {
			u.cancel()
			return nil, ctx.Err()
		}
		u.previews++
		if u.previews == 2 {
			if u.fault == "boundary" {
				u.now = u.now.Add(1500 * time.Millisecond)
			}
			if u.fault == "expired-place" {
				u.now = u.now.Add(1501 * time.Millisecond)
			}
		}
		u.row, u.col = int(in["row"].(int64)), int(in["column"].(int64))
		q := u.items[u.held-1]
		dx, dy := 23+(2*u.col-2+q.w)*u.pitch/2, 168+(2*u.row-2+q.h)*u.pitch/2
		ok := u.x == (dx*3+2)/4*4/3 && u.y == (dy*3+2)/4*4/3 && !(u.fault == "preview" && u.previews == 2)
		return json.Marshal(snapshotObject{"processId": 7, "capturedAt": u.stamp(), "source": "resident-wgc", "matches": ok})
	case "poe2/stash-swap-pick", "poe2/return-item-click", "poe2/return-item-aim":
		if err := u.move[id].ValidateInput(in); err != nil {
			return nil, err
		}
		x, y := int(in["x"].(int64)), int(in["y"].(int64))
		if id == "poe2/return-item-aim" {
			u.x, u.y = x, y
			return json.RawMessage("{}"), nil
		}
		if (u.held == 0) != (id == "poe2/stash-swap-pick") {
			return nil, fmt.Errorf("unexpected pickup")
		}
		if u.fault == "delay" || u.fault == "delay-place" && u.clicks == 1 {
			u.old = append([]cleanupPiece(nil), u.items...)
			u.lag = 2
			if u.fault == "delay-place" {
				u.lag = 3
			}
		}
		u.clicks++
		if u.held == 0 {
			if u.underCursor() == 0 || u.cell(1+(y*4/3-168)/u.pitch, 1+(x*4/3-23)/u.pitch) != u.underCursor() {
				return nil, fmt.Errorf("bad pickup")
			}
			if u.fault == "ignored" {
				return json.RawMessage("{}"), nil
			}
			q := u.items[u.underCursor()-1]
			if x != ((23+(2*q.col-1)*u.pitch/2)*3+2)/4 || y != ((168+(2*q.row-1)*u.pitch/2)*3+2)/4 {
				return nil, fmt.Errorf("click not at origin")
			}
			u.held = u.underCursor()
			u.items[u.held-1].gone = true
		} else {
			if x*4/3 != u.x || y*4/3 != u.y || u.previews != 2 {
				return nil, fmt.Errorf("bad drop")
			}
			if u.fault == "lost" {
				return nil, fmt.Errorf("uncertain click")
			}
			q := &u.items[u.held-1]
			q.gone, q.row, q.col = false, u.row, u.col
			if u.fault == "misplaced" {
				q.col--
			}
			u.held, u.previews = 0, 0
		}
		return json.RawMessage("{}"), nil
	}
	return u.cleanupUI.Call(ctx, id, in)
}

func TestPoE2StashSwap(t *testing.T) {
	dir, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	p := loadCleanup(t)
	var err error
	p.main, err = Load(filepath.Join(dir, "stash-swap"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"stash-swap-pick", "return-item-click", "return-item-aim"} {
		p.move["poe2/"+name], err = pointeraction.Load(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
	}
	p.observe["poe2/return-item-highlight"], err = scriptpackage.Load(filepath.Join(dir, "return-item-highlight"), "poe2/return-item-highlight")
	if err != nil {
		t.Fatal(err)
	}
	for _, layout := range []string{"NORMAL", "QUAD"} {
		for _, tc := range []struct {
			fault, want string
			clicks      int
		}{
			{"ok", "VERIFIED", 6}, {"protected", "VERIFIED", 6}, {"material", "VERIFIED", 6}, {"max", "VERIFIED", 40},
			{"delay", "VERIFIED", 6}, {"delay-place", "SWAP_DELTA", 2}, {"late-tab", "SWAP_PAGE", 0}, {"extra-removal", "SWAP_DELTA", 1}, {"wrong-after", "SWAP_IDENTITY", 2}, {"misplaced", "SWAP_DELTA", 2}, {"single", "VERIFIED", 2}, {"wrong-plan", "SWAP_PLAN_IDENTITY", 0}, {"overlap", "SWAP_PLAN_OCCUPANCY", 0}, {"tab", "SWAP_PAGE", 0}, {"axes", "SWAP_GRID", 0}, {"pid", "SWAP_STALE", 0}, {"board", "SWAP_DELTA", 0}, {"extent", "SWAP_FOOTPRINT", 0}, {"cursor", "SWAP_CURSOR", 0}, {"no-update", "SWAP_IDENTITY", 0}, {"unknown", "VERIFIED", 6},
			{"unknown-ambiguous", "SWAP_UNPROVEN", 0}, {"unknown-missing", "SWAP_UNPROVEN", 0},
			{"unknown-nocopy", "SWAP_IDENTITY", 0}, {"unknown-wrong", "SWAP_INITIAL_IDENTITY", 0},
			{"raw-empty", "SWAP_DELTA", 0}, {"raw-vacated", "SWAP_DELTA", 1}, {"raw-drift", "SWAP_DELTA", 1},
			{"raw-dense", "VERIFIED", 4}, {"raw-stable", "VERIFIED", 2}, {"raw-clear", "SWAP_DELTA", 1}, {"raw-land", "VERIFIED", 6},
			{"raw-wrong", "SWAP_IDENTITY", 2}, {"raw-final", "SWAP_DELTA", 2},
			{"boundary", "VERIFIED", 6}, {"expired-pick", "SWAP_EXPIRED", 0}, {"expired-place", "SWAP_EXPIRED", 1}, {"journal-pick", "SWAP_EXPIRED", 0}, {"journal-place", "SWAP_EXPIRED", 1}, {"slow-panel", "VERIFIED", 6}, {"final-origin", "SWAP_FOOTPRINT", 0}, {"held-tab", "SWAP_PAGE", 1}, {"cancel-held", "cancel", 1}, {"post-tab", "SWAP_PAGE", 1}, {"ignored", "SWAP_DELTA", 1}, {"preview", "SWAP_PREVIEW", 1}, {"lost", "uncertain click", 2}, {"source-changed", "SWAP_IDENTITY", 2},
		} {
			t.Run(layout+"/"+tc.fault, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				u := &swapUI{cleanupUI: cleanupFixture(p, layout, tc.fault, cancel)}
				u.unknownInterior = true
				r, c := u.n/2, 4
				if strings.HasPrefix(tc.fault, "unknown") {
					c = 2
				}
				u.items = []cleanupPiece{{row: r, col: c, w: 2, h: 3}, {row: 1, col: 7, w: 2, h: 3}}
				if tc.fault == "raw-dense" {
					u.items = nil
					for i := 0; i < 36; i++ {
						u.items = append(u.items, cleanupPiece{row: 1 + i/3, col: 1 + 2*(i%3), w: 2, h: 1})
					}
				}
				var grid strings.Builder
				for i := 0; i < u.n*u.n; i++ {
					if u.cell(1+i/u.n, 1+i%u.n) > 0 {
						grid.WriteString("O")
					} else {
						grid.WriteString("E")
					}
				}
				step := func(y, x, ty, tx, j int) snapshotObject {
					return snapshotObject{"row": y, "column": x, "toRow": ty, "toColumn": tx, "width": 2, "height": 3, "fingerprint": cleanupHash(j)}
				}
				last := step(u.n-2, u.n-1, 1, 7, 1)
				steps := []any{step(r, c, u.n-2, u.n-1, 1), step(1, 7, r, c, 2), last}
				switch tc.fault {
				case "raw-dense":
					steps = []any{
						snapshotObject{"row": 1, "column": 5, "toRow": 1, "toColumn": 7, "width": 2, "height": 1, "fingerprint": cleanupHash(3)},
						snapshotObject{"row": 1, "column": 7, "toRow": 1, "toColumn": 5, "width": 2, "height": 1, "fingerprint": cleanupHash(3)},
					}
				case "single", "raw-stable":
					steps = steps[:1]
				case "wrong-plan":
					last["fingerprint"] = cleanupHash(2)
				case "overlap":
					last["toRow"], last["toColumn"] = r, c
				case "max":
					steps = nil
					for i := 0; i < 10; i++ {
						steps = append(steps, step(r, c, 1, 1, 1), step(1, 1, r, c, 1))
					}
				}
				in := snapshotObject{"expectedProcessId": 7, "modifier": "WIN_AS_CTRL", "tabIndex": 2, "tabCount": 5, "layout": layout, "confirmation": "MOVE_WITHIN_STASH", "reviewedAt": "1970-01-01T00:00:01Z", "occupancy": grid.String(), "steps": steps}
				if tc.fault == "max" {
					in["steps"] = append(steps, last)
					if p.main.ValidateInput(in) == nil {
						t.Fatal("accepted 21 steps")
					}
					in["steps"] = steps
				}
				rep := &swapReporter{ui: u}
				out, err := (Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}).Run(ctx, p.main, in, u, rep)
				if u.clicks != tc.clicks || !strings.Contains(fmt.Sprint(string(out), err), tc.want) || (err == nil) != (tc.want == "VERIFIED") {
					t.Fatalf("clicks=%d %s %v", u.clicks, out, err)
				}
				if tc.fault == "extra-removal" && u.reads != 1 || tc.fault == "ignored" && u.reads != 3 || tc.fault == "delay-place" && u.reads != 4 {
					t.Fatalf("unexpected reads %d", u.reads)
				}
				if tc.fault == "raw-dense" && u.copies != 10 {
					t.Fatalf("copies=%d, expected 6 initial and 4 transfer", u.copies)
				}
				events := fmt.Sprintf("%s", rep.payloads)
				pending := u.clicks
				// Stale observations must stop before recording a pending click.
				if tc.want == "SWAP_EXPIRED" {
					stage := "BEFORE_EVENT"
					if strings.HasPrefix(tc.fault, "journal-") {
						pending++
						stage = "AFTER_EVENT"
					}
					if !strings.Contains(err.Error(), "ageMs=1501") || !strings.Contains(err.Error(), "stage="+stage) || !strings.Contains(err.Error(), "dispatched=false") {
						t.Fatal(err)
					}
				}
				if strings.Count(events, "_PENDING") != pending {
					t.Fatal(events)
				}
				if tc.fault == "single" || tc.fault == "raw-stable" {
					if u.cell(r, c) != 0 || u.cell(u.n, u.n) != 1 || u.cell(1, 7) != 2 {
						t.Fatal("one-way delta")
					}
					grid.Reset()
					for i := 0; i < u.n*u.n; i++ {
						if u.cell(i/u.n+1, i%u.n+1) != 0 {
							grid.WriteByte('O')
						} else {
							grid.WriteByte('E')
						}
					}
				}
				if err == nil && (strings.Count(events, "VERIFIED") != len(steps) || !strings.Contains(string(out), grid.String()) || u.held != 0) {
					t.Fatal(events)
				}
				if tc.fault == "source-changed" && strings.Count(events, "VERIFIED") != 1 {
					t.Fatal(events)
				}
			})
		}
	}
}

func TestStashSwapPickScope(t *testing.T) {
	dir, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/stash-swap-pick")
	pick, err := pointeraction.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{12, 24} {
		pitch := 840 / n
		for i := 0; i < n; i++ {
			for j := 0; j < n; j++ {
				x, y := (23+(2*i+1)*pitch/2)*3, (168+(2*j+1)*pitch/2)*3
				if err := pick.ValidateInput(snapshotObject{"expectedProcessId": 7, "x": (x + 2) / 4, "y": (y + 2) / 4}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	for _, p := range [][2]int{{1298, 617}, {31, 139}, {30, 152}} {
		if pick.ValidateInput(snapshotObject{"expectedProcessId": 7, "x": p[0], "y": p[1]}) == nil {
			t.Fatalf("accepted %v", p)
		}
	}
}

func TestStashSwapPlacementDomain(t *testing.T) {
	dir, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	aim, err := pointeraction.Load(filepath.Join(dir, "return-item-aim"))
	if err != nil {
		t.Fatal(err)
	}
	drop, err := pointeraction.Load(filepath.Join(dir, "return-item-click"))
	if err != nil {
		t.Fatal(err)
	}
	preview, err := scriptpackage.Load(filepath.Join(dir, "return-item-highlight"), "poe2/return-item-highlight")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{12, 24} {
		pitch := 840 / n
		layout := map[int]string{12: "NORMAL", 24: "QUAD"}[n]
		for w := 1; w <= 2; w++ {
			for h := 1; h <= 4; h++ {
				for i := 0; i+w <= n; i++ {
					for j := 0; j+h <= n; j++ {
						x, y := ((23+(2*i+w)*pitch/2)*3+2)/4, ((168+(2*j+h)*pitch/2)*3+2)/4
						if err := aim.ValidateInput(snapshotObject{"expectedProcessId": 7, "x": x * 4 / 3, "y": y * 4 / 3}); err != nil {
							t.Fatal(err)
						}
						if err := drop.ValidateInput(snapshotObject{"expectedProcessId": 7, "x": x, "y": y}); err != nil {
							t.Fatal(err)
						}
						if err := preview.ValidateInputs(snapshotObject{"layout": layout, "row": j + 1, "column": i + 1, "width": w, "height": h}); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
		}
	}
}
