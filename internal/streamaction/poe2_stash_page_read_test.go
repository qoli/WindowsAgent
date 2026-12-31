package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
	"github.com/qoli/WindowsAgent/internal/scriptrunner"
)

// The broker only serves explicitly populated synthetic fields. No process is opened.
type pageMap = map[string]any
type pageMemory struct {
	scriptrunner.Broker
	fields       map[int]any
	fault        string
	calls, roots int
}

const pageBase = 0x100000

func syntheticPage(n int, fault string) *pageMemory {
	b := pageBase
	f := map[int]any{b: 0x5a4d, b + 60: 128, b + 128: 0x4550, b + 132: 0x8664, b + 134: 1, b + 148: 240,
		b + 392: "2E74657874000000", b + 400: 4096, b + 404: 4096, b + 428: 0x20000000,
		b + 8192: 0x200000, 0x200010: 0x210000, 0x210000: 0x220000, 0x220308: 0x300000, 0x400000 + 22*8: 0}
	for i, idx := range []int{37, 2, 0, 0, 0, 1, 1, 0, 0, 0, -1} {
		a := 0x300000 + i*4096
		v := 0x400000 + i*8192
		f[a+8], f[a+360], f[a+16] = a, 2048, v
		if idx >= 0 {
			f[a+24], f[v+idx*8] = v+8*(idx+1), a+4096
		} else {
			f[a+24] = v + 8*n
		}
	}
	for i := 0; i < n; i++ {
		a := 0x500000 + i*4096
		e := 0x800000 + i*4096
		f[0x414000+i*8] = a
		f[a+8], f[a+360] = a, 2048
		col, row, w, h := i%24, i/24, 1, 1
		if n == 2 {
			col, row, w, h = 1+2*i, 0, 2, 4
		}
		unit := 1400.0 / 36
		f[a+256], f[a+260], f[a+624], f[a+628] = float64(col)*unit, float64(row)*unit, float64(w)*unit, float64(h)*unit
		f[a+1248], f[e+8] = e, e+256
		key := "Metadata/Items/Test/Example"
		if n == 576 {
			key = "Metadata/Items/" + strings.Repeat("X", 185)
		}
		raw := strings.Builder{}
		for _, ch := range key {
			fmt.Fprintf(&raw, "%02X00", ch)
		}
		f[e+264], f[e+280], f[e+512] = e+512, len(key), raw.String()
		// Unread sentinels, same base, distinct entities and rolls.
		f[e+144], f[e+888] = 65537, 17+i
	}
	switch fault {
	case "second", "two":
		f[0x307018] = 0x40e010
		f[0x40e000], f[0x40e008] = 0x3e0000, 0x308000
		f[0x3e0168] = 0
		if fault == "two" {
			f[0x3e0168] = 2048
		}
	case "overlap":
		f[0x501100] = f[0x500100]
	case "duplicate":
		f[0x5014e0] = f[0x5004e0]
	case "oversize":
		f[0x30a018] = 0x414000 + 577*8
	case "bad-list":
		f[0x30a018] = 0x414009
	case "root":
		f[0x300168] = 0
	case "ancestor":
		f[0x301168] = 0
	case "hidden":
		f[0x501168] = 0
		f[0x308168] = 0
	case "size":
		f[0x500270] = 0
	case "key":
		f[0x800118] = 0
	case "scale":
		f[0x500100], f[0x501100] = 0.0, 2*1400.0/36
	}
	return &pageMemory{fields: f, fault: fault}
}

func (m *pageMemory) Call(_ context.Context, ns, op string, args pageMap) (any, error) {
	m.calls++
	if ns != "memory" || m.calls > 512 {
		return nil, errors.New("forbidden call")
	}
	switch op {
	case "modules":
		pid := 42
		if m.fault == "pid" {
			pid++
		}
		return pageMap{"process": pageMap{"pid": pid}, "modules": []any{pageMap{"name": "PathOfExileSteam.exe", "baseAddress": "0x100000", "size": 16384}}}, nil
	case "scan":
		if m.fault == "budget" {
			return nil, &scriptrunner.BrokerError{Code: "MEMORY_LIMIT", Cause: errors.New("budget")}
		}
		if m.fault == "permission" {
			return nil, &scriptrunner.BrokerError{Code: "DENIED", FallbackEligible: true, Cause: errors.New("denied")}
		}
		if fmt.Sprint(args["regions"]) != "[map[base_address:0x101000 size:4096]]" {
			return nil, fmt.Errorf("scope %v", args)
		}
		hits := []any{pageMap{"address": "0x101010"}}
		if m.fault == "signature" {
			hits = nil
		}
		if m.fault == "ambiguous" {
			hits = append(hits, hits[0])
		}
		return pageMap{"matches": hits}, nil
	case "resolveRip":
		return pageMap{"targetAddress": "0x102000"}, nil
	case "readBatch":
		rows := []any{}
		for _, r := range args["reads"].([]any) {
			req := r.(pageMap)
			a, _ := strconv.ParseInt(req["address"].(string), 0, 64)
			v, ok := m.fields[int(a)]
			if !ok || a >= 0x800000 && (a%4096 == 144 || a%4096 == 888) {
				return nil, fmt.Errorf("unexpected read %x", a)
			}
			if a == 0x102000 {
				m.roots++
			}
			if m.fault == "focus-changed" && m.roots == 4 && a == 0x707340 {
				v = 0
			}
			if m.fault == "changedkey" && m.roots == 4 && a == 0x800200 {
				v = strings.Replace(v.(string), "4500", "4600", 1)
			}
			if m.fault == "moved" && m.roots == 4 && a == 0x500100 {
				v = 0
			}
			size := map[string]int{"u16": 2, "u32": 4, "pointer": 8, "f32": 4}[req["type"].(string)]
			if size == 0 {
				size = int(req["length"].(int64))
			}
			rows = append(rows, pageMap{"address": fmt.Sprintf("0x%016X", a), "type": req["type"], "bytesRead": size, "value": v})
		}
		if m.fault == "truncated" {
			rows = nil
		}
		return pageMap{"reads": rows}, nil
	}
	return nil, errors.New("unknown memory op")
}

type pageCaller struct {
	memory *pageMemory
	pkg    *scriptpackage.Package
	ids    []string
}

func (c *pageCaller) Call(ctx context.Context, id string, in pageMap) (json.RawMessage, error) {
	c.ids = append(c.ids, id)
	ts := fmt.Sprintf("2026-01-01T00:00:%02dZ", len(c.ids))
	fault := c.memory.fault
	switch id {
	case "poe2/stash-page-memory":
		r, err := scriptrunner.New(c.memory)
		if err != nil {
			return nil, err
		}
		return r.Run(ctx, c.pkg, in)
	case "poe2/snapshot-panel":
		layout, tab := "QUAD", 1
		if fault == "normal" {
			layout = "NORMAL"
		}
		if fault == "switch" && len(c.ids) > 1 {
			tab++
		}
		return json.Marshal(pageMap{"processId": 42, "capturedAt": ts, "panel": "STASH", "inputMode": "KEYBOARD", "layout": layout, "selected": tab, "tabCount": 2})
	case "poe2/stash-grid":
		n := 288
		if in["layout"] == "NORMAL" {
			n = 144
		}
		if fault == "stale" {
			ts = "2026-01-01T00:00:00Z"
		}
		return json.Marshal(pageMap{"processId": 42, "source": "resident-wgc", "layout": in["layout"], "states": strings.Repeat("U", n), "times": []string{ts}})
	}
	return nil, fmt.Errorf("forbidden child %q", id)
}

func TestPOE2StashPageRead(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	p, err := Load(filepath.Join(root, "stash-page-read"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := scriptpackage.Load(filepath.Join(root, "stash-page-memory"), "poe2/stash-page-memory")
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []pageMap{{}, {"expectedProcessId": 0}, {"expectedProcessId": 42, "tabIndex": 1}, {"expectedProcessId": 42, "mode": "OTHER"}, {"expectedProcessId": 42, "address": "invalid"}} {
		if p.ValidateInput(invalid) == nil {
			t.Fatal("invalid request accepted", invalid)
		}
	}
	failureCodes := map[string]string{
		"two": "PAGE_VISIBLE_WINDOWS_2_OF_2", "changedkey": "PAGE_METADATA_CHANGED", "oversize": "PAGE_VECTOR", "bad-list": "PAGE_POINTER", "budget": "MEMORY_LIMIT", "permission": "DENIED",
		"pid": "PAGE_PID", "ambiguous": "PAGE_AMBIGUOUS", "truncated": "PAGE_SHORT_BATCH", "overlap": "PAGE_OVERLAP",
		"duplicate": "PAGE_DUPLICATE_ENTITY", "size": "PAGE_EXTENT", "moved": "PAGE_CHANGED",
		"key": "PAGE_KEY_LENGTH", "switch": "PAGE_BINDING", "stale": "PAGE_TIME",
	}
	for _, tc := range []struct {
		fault, mode, status string
		n                   int
	}{
		{"second", "", "PARTIAL_ITEMS", 2}, {"two", "", "", 2}, {"adjacent", "", "PARTIAL_ITEMS", 2},
		{"full", "MEMORY_ONLY", "PARTIAL_ITEMS", 576},
		{"hidden", "", "PARTIAL_ITEMS", 2},
		{"scale", "MEMORY_ONLY", "AMBIGUOUS_SCALE", 2},
		{"empty", "MEMORY_THEN_GRID", "OCCUPANCY_ONLY", 0},
		{"signature", "MEMORY_THEN_GRID", "OCCUPANCY_ONLY", 2},
		{"normal", "SCREEN_ONLY", "OCCUPANCY_ONLY", 2},
		{"empty", "MEMORY_ONLY", "NO_VISIBLE_ITEMS", 0},
		{"switch", "SCREEN_ONLY", "", 2},
		{"stale", "SCREEN_ONLY", "", 2},
		{"root", "", "PARTIAL_ITEMS", 2}, {"changedkey", "", "", 2}, {"oversize", "", "", 2}, {"budget", "", "", 2}, {"scale", "MEMORY_THEN_GRID", "OCCUPANCY_ONLY", 2}, {"pid", "", "", 2},
		{"ambiguous", "", "", 2},
		{"permission", "", "", 2},
		{"truncated", "", "", 2},
		{"overlap", "", "", 2},
		{"duplicate", "", "", 2},
		{"ancestor", "", "PARTIAL_ITEMS", 2},
		{"size", "", "", 2},
		{"moved", "", "", 2},
		{"key", "", "", 2},
		{"bad-list", "", "", 2},
	} {
		t.Run(tc.fault+tc.mode, func(t *testing.T) {
			c := &pageCaller{memory: syntheticPage(tc.n, tc.fault), pkg: m}
			input := pageMap{"expectedProcessId": 42}
			if tc.mode != "" {
				input["mode"] = tc.mode
			}
			raw, err := (Runner{}).Run(context.Background(), p, input, c, &fixtureReporter{})
			if tc.mode == "SCREEN_ONLY" {
				if c.memory.calls != 0 {
					t.Fatal(c.ids)
				}
			} else if tc.status != "OCCUPANCY_ONLY" && fmt.Sprint(c.ids) != "[poe2/stash-page-memory]" {
				t.Fatal(c.ids, err)
			}
			if tc.status == "" {
				if err == nil || len(raw) > 0 {
					t.Fatal("accepted invalid page")
				}
				if code := failureCodes[tc.fault]; code == "" || !strings.Contains(err.Error(), code) {
					t.Fatalf("expected %q, got %v", code, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var out pageMap
			if json.Unmarshal(raw, &out) != nil || out["status"] != tc.status || strings.Contains(string(raw), "0x") {
				t.Fatal("unexpected output", out["status"])
			}
			if tc.status == "PARTIAL_ITEMS" {
				if out["tabIndex"] != nil || out["tabCount"] != nil || out["source"] != "process-memory" || len(out["attempts"].([]any)) != 1 {
					t.Fatal("invalid provenance")
				}
				items := out["items"].([]any)
				want := tc.n

				if len(items) != want || c.memory.roots != 4 {
					t.Fatal(len(items), c.memory.roots)
				}
				for i, it := range items {
					row := it.(pageMap)
					if row["identification"] != "UNKNOWN" || row["rolls"] != nil || row["fingerprint"] != nil {
						t.Fatal(row)
					}
					if tc.n == 2 && (row["width"] != 2.0 || row["height"] != 4.0 || row["column"] != float64(2+2*i) || row["metadataKey"] != "Test/Example") {
						t.Fatal(row)
					}
				}
			} else if out["items"] != nil {
				t.Fatal("invented items")
			}
			if tc.status == "OCCUPANCY_ONLY" {
				want, n := 2, 576
				if tc.mode == "SCREEN_ONLY" {
					want, n = 1, 144
				}
				attempts := out["attempts"].([]any)
				if want == 2 {
					reason := map[string]string{"scale": "AMBIGUOUS_SCALE", "empty": "NO_VISIBLE_ITEMS", "signature": "NO_SIGNATURE"}[tc.fault]
					if attempts[0].(pageMap)["status"] != reason || attempts[0].(pageMap)["source"] != "process-memory" {
						t.Fatal(attempts)
					}
				}
				if attempts[len(attempts)-1].(pageMap)["source"] != "resident-wgc" {
					t.Fatal(attempts)
				}
				if len(attempts) != want || out["states"] != strings.Repeat("U", n) {
					t.Fatal(c.ids)
				}
			}
		})
	}
}

type visibleCaller struct {
	calls []string
	bad   bool
}

func (v *visibleCaller) Call(_ context.Context, id string, q pageMap) (json.RawMessage, error) {
	v.calls = append(v.calls, id)
	switch id {
	case "poe2/stash-page-memory":
		if q["surfaceOnly"] != true || q["surface"] != "STASH" {
			return nil, errors.New("bad probe")
		}
		return json.Marshal(pageMap{"processId": 42, "status": "SURFACE_VISIBLE"})
	case "poe2/snapshot-panel":
		return json.RawMessage(`{"processId":42,"panel":"STASH","inputMode":"KEYBOARD","selected":1,"tabCount":2,"layout":"QUAD","capturedAt":"2026-01-01T00:00:00Z"}`), nil
	case "poe2/select-stash-tab":
		return json.RawMessage(`{"processId":42,"panel":"STASH","inputMode":"KEYBOARD","selected":2,"tabCount":2,"layout":"NORMAL","capturedAt":"2026-01-01T00:00:02Z"}`), nil
	case "poe2/stash-page-read":
		geom := "12x12"
		if q["surface"] == "BACKPACK" {
			if q["visibleBag"] != true {
				return nil, errors.New("missing visible bag selector")
			}
			geom = "12x5"
		} else if q["layout"] == "QUAD" {
			geom = "24x24"
		}
		pid := 42
		if v.bad {
			pid++
		}
		if q["details"] != true {
			return nil, errors.New("no details")
		}
		return json.Marshal(pageMap{"processId": pid, "surface": q["surface"], "geometry": geom, "status": "PARTIAL_ITEMS", "source": "process-memory", "attempts": []any{pageMap{"source": "process-memory", "status": "PARTIAL_ITEMS"}}, "missing": []string{"fingerprint"}, "items": []any{pageMap{"row": 1, "column": 1, "width": 2, "height": 4, "metadataKey": "Test", "identification": "UNKNOWN"}}})
	}
	return nil, fmt.Errorf("forbidden %s", id)
}
func TestPOE2VisibleConsumers(t *testing.T) {
	for _, n := range []string{"snapshot", "backpack-audit", "merchant-list"} {
		t.Run(n, func(t *testing.T) {
			root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/" + n)
			p, e := Load(root)
			if e != nil {
				t.Fatal(e)
			}
			q := pageMap{"expectedProcessId": 42, "mode": "VISIBLE_CONTENT"}
			if n == "snapshot" {
				q = pageMap{"expectedProcessId": 42, "modifier": "WIN_AS_CTRL", "visibleContent": true}
			}
			for _, bad := range []bool{false, true} {
				v := &visibleCaller{bad: bad}
				report := &fixtureReporter{}
				raw, err := (Runner{}).Run(context.Background(), p, q, v, report)
				if bad {
					if err == nil || len(raw) > 0 {
						t.Fatal("accepted foreign binding")
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				if n == "snapshot" {
					if strings.Join(v.calls, ",") != "poe2/stash-page-memory,poe2/snapshot-panel,poe2/stash-page-read,poe2/select-stash-tab,poe2/stash-page-read" || !strings.Contains(string(raw), "DELIVERED") {
						t.Fatal(v.calls, string(raw))
					}
					seals := 0
					for _, ev := range report.payloads {
						if strings.Contains(string(ev), `"field":"commit"`) {
							seals++
						}
					}
					if seals != 2 {
						t.Fatal(seals)
					}
				} else if len(v.calls) != 1 {
					t.Fatal(v.calls)
				}
			}
		})
	}
}

// A clipped group exposes only layout bounds. It deliberately has no readable
// item vector. The visible row contains one item in the last column.
func TestPOE2VisibleGemViewport(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	_, err := Load(filepath.Join(root, "stash-page-read"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := scriptpackage.Load(filepath.Join(root, "stash-page-memory"), "poe2/stash-page-memory")
	if err != nil {
		t.Fatal(err)
	}
	for _, dy := range []int{0, -64, 820} {
		b := syntheticPage(1, "")
		f := b.fields
		node := func(a, x, y, w, h int, children ...int) {
			v := a + 2048
			f[a+8], f[a+360], f[a+16], f[a+24] = a, 2048, v, v+8*len(children)
			f[a+256], f[a+260], f[a+624], f[a+628] = float64(x), float64(y), float64(w), float64(h)
			for i, c := range children {
				f[v+8*i] = c
			}
		}
		f[0x600168] = 0
		node(0x309000, 5, 5, 933, 933, 0x600000, 0x601000)
		node(0x601000, 0, 0, 906, 840, 0x602000)
		node(0x602000, 0, 0, 892, 826, 0x600000, 0x603000)
		node(0x603000, 0, dy, 849, 1450, 0x604000, 0x605000)
		node(0x604000, 0, 0, 857, 119, 0x608000, 0x606000)
		node(0x608000, 0, 8, 858, 40, 0x609000)
		node(0x609000, 10, 3, 79, 35)
		f[0x609368], f[0x609370] = 0, 0
		node(0x605000, 0, 1000, 857, 119)
		delete(f, 0x605010)
		node(0x606000, 0, 48, 853, 71, 0x607000)
		node(0x607000, 781, 0, 71, 71, 0x500000)
		f[0x800128] = 0x900000
		for i := 0; i < 3; i++ {
			f[0x800010+i*8] = 0
			f[0x900028+i*8] = 0
		}
		c := &pageCaller{memory: b, pkg: m}
		raw, e := c.Call(context.Background(), "poe2/stash-page-memory", pageMap{"expectedProcessId": 42, "layout": "GEMS_VISIBLE", "details": true, "window": pageMap{"start": 0, "centres": []any{322 + dy}, "counts": []any{1}}})
		if fmt.Sprint(c.ids) != "[poe2/stash-page-memory]" {
			t.Fatal(c.ids)
		}
		if dy != 0 {
			if e == nil {
				t.Fatal(dy, e)
			}
			continue
		}
		if e != nil {
			t.Fatal(e)
		}
		var out pageMap
		if json.Unmarshal(raw, &out) != nil || out["items"].([]any)[0].(pageMap)["column"] != 12.0 {
			t.Fatal(string(raw))
		}
	}
}

type visibleQuoteCaller struct {
	visibleCaller
	changed bool
	flip    bool
}

func (v *visibleQuoteCaller) Call(ctx context.Context, id string, in pageMap) (json.RawMessage, error) {
	if id == "poe2/stash-page-read" {
		raw, err := v.visibleCaller.Call(ctx, id, in)
		if err != nil {
			return nil, err
		}
		var res pageMap
		if err = json.Unmarshal(raw, &res); err != nil {
			return nil, err
		}
		res["items"].([]any)[0].(pageMap)["corrupted"] = false
		return json.Marshal(res)
	}
	v.calls = append(v.calls, id)
	switch id {
	case "poe2/inventory-move", "poe2/merchant-move":
		return json.RawMessage("{}"), nil
	case "poe2/stash-page-memory":
		if in["surface"] != "SHOP" || in["details"] != true || in["quoteAt"] == nil {
			return nil, errors.New("missing tooltip binding")
		}
		key := "Test"
		if v.changed {
			key = "Other"
		}
		return json.Marshal(pageMap{"processId": 42, "status": "PARTIAL_ITEMS", "items": []any{pageMap{"row": 1, "column": 1, "width": 2, "height": 4, "metadataKey": key, "corrupted": v.flip, "identification": "UNKNOWN", "price": pageMap{"amount": "3", "currency": "神聖石"}}}})
	}
	return nil, fmt.Errorf("unexpected action %s", id)
}

func TestPOE2VisibleQuote(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/merchant-list")
	p, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []*visibleQuoteCaller{{}, {changed: true}, {flip: true}} {
		raw, err := (Runner{}).Run(context.Background(), p, pageMap{"mode": "VISIBLE_CONTENT", "readPrices": true, "expectedProcessId": 42}, v, &fixtureReporter{})
		if v.changed || v.flip {
			if err == nil || !strings.Contains(err.Error(), "VISIBLE_SHOP_CHANGED") {
				t.Fatal(err)
			}
			continue
		}
		if err != nil || !strings.Contains(string(raw), "神聖石") || strings.Join(v.calls, ",") != "poe2/stash-page-read,poe2/merchant-move,poe2/stash-page-memory,poe2/inventory-move" {
			t.Fatal(err, v.calls, string(raw))
		}
	}
}

func TestVisibleSurfaceProbe(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/stash-page-memory")
	m, e := scriptpackage.Load(root, "poe2/stash-page-memory")
	if e != nil {
		t.Fatal(e)
	}
	for fault, want := range map[string]string{"root": "SURFACE_HIDDEN", "ancestor": "SURFACE_HIDDEN", "second": "SURFACE_VISIBLE", "two": "PAGE_VISIBLE_WINDOWS", "permission": "DENIED", "signature": "NO_SIGNATURE"} {
		t.Run(fault, func(t *testing.T) {
			c := &pageCaller{memory: syntheticPage(2, fault), pkg: m}
			out, err := c.Call(context.Background(), "poe2/stash-page-memory", pageMap{"surfaceOnly": true, "surface": "STASH", "expectedProcessId": 42})
			if !strings.Contains(string(out)+fmt.Sprint(err), want) || strings.Contains(string(out), "items") || len(c.ids) != 1 {
				t.Fatal(string(out), err, c.ids)
			}
		})
	}
}

type visibleDeck struct {
	seq, section, reads int
	fault               string
}

func (v *visibleDeck) Call(_ context.Context, id string, q pageMap) (json.RawMessage, error) {
	v.seq++
	out := pageMap{"processId": 42, "capturedAt": fmt.Sprintf("2026-01-01T00:00:%02dZ", v.seq)}
	switch id {
	case "poe2/stash-page-memory":
		if v.seq != 1 || q["surfaceOnly"] != true {
			return nil, fmt.Errorf("probe order")
		}
		return json.Marshal(pageMap{"processId": 42, "status": "SURFACE_VISIBLE"})
	case "poe2/select-stash-section", "poe2/snapshot-panel":
		if id == "poe2/select-stash-section" {
			v.section = int(q["section"].(int64))
		}
		out["panel"], out["inputMode"], out["layout"], out["section"], out["selected"], out["tabCount"] = "STASH", "KEYBOARD", "FRAGMENTS", v.section, 1, 1
	case "poe2/stash-page-read", "poe2/stash-special":
		n := map[int]int{2: 9, 3: 2}[v.section]
		if id == "poe2/stash-special" {
			if n == 0 && q["patch"] == true && v.reads == 1 && v.fault == "layout" {
				out["checked"], out["measurement"], out["candidates"] = 20, "FIXED_SLOTS", []any{}
				return json.Marshal(out)
			}
			if q["patch"] != true || n == 0 || v.reads == 0 {
				return nil, fmt.Errorf("unexpected image read %v", q)
			}
			votes := make([]int, n)
			for i := range votes {
				votes[i] = 32
			}
			if v.fault == "weak" {
				votes[0] = 20
			}
			out["votes"], out["group"], out["checked"], out["measurement"] = votes, 1, n, "GROUP_PATCH"
		} else {
			if q["mode"] != "MEMORY_ONLY" {
				return nil, fmt.Errorf("wrong mode")
			}
			v.reads++
			meta := pageMap{"slotCount": 1}
			if v.fault == "layout" && v.section == 1 {
				return json.Marshal(pageMap{"processId": 42, "source": "process-memory", "status": "NO_VISIBLE_ITEMS", "special": meta})
			}
			if n > 0 {
				counts := make([]int, n)
				counts[0] = 1
				meta = pageMap{"group": 0, "page": 1, "counters": counts}
			}
			key := "Test"
			if v.fault == "changed" && v.reads == 3 {
				key = "Other"
			}
			return json.Marshal(pageMap{"processId": 42, "source": "process-memory", "geometry": "SPECIAL", "special": meta, "status": "PARTIAL_ITEMS", "items": []any{pageMap{"metadataKey": key, "row": 1, "column": 1, "height": 1, "width": 1, "identification": "UNKNOWN"}}})
		}
	default:
		return nil, fmt.Errorf("unexpected %s", id)
	}
	return json.Marshal(out)
}
func TestVisibleDeck(t *testing.T) {
	p := loadPoE2Stream(t, "snapshot")
	for fault, want := range map[string]string{"": "DELIVERED", "layout": "SNAPSHOT_FIXED_LAYOUT", "weak": "SNAPSHOT_MEMORY_PATCH", "changed": "SNAPSHOT_SECTION_CONTENT_CHANGED"} {
		t.Run(fault, func(t *testing.T) {
			v := &visibleDeck{section: 1, fault: fault}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), p, pageMap{"expectedProcessId": 42, "modifier": "CTRL", "visibleContent": true}, v, &fixtureReporter{})
			if (err == nil) != (fault == "") || !strings.Contains(string(out)+fmt.Sprint(err), want) {
				t.Fatal(string(out), err, v)
			}
		})
	}
}

type inspectCaller struct {
	visibleCaller
	changed bool
	flip    bool
	reads   int
}

func (v *inspectCaller) Call(ctx context.Context, id string, q pageMap) (json.RawMessage, error) {
	it := pageMap{"row": 24, "column": 24, "width": 1, "height": 1, "baseName": "裝備", "metadataKey": "Test", "rarity": "RARE", "identification": "UNKNOWN"}
	if id == "poe2/stash-page-read" && q["layout"] == "QUAD" {
		return json.Marshal(pageMap{"processId": 42, "surface": "STASH", "geometry": "24x24", "status": "PARTIAL_ITEMS", "source": "process-memory", "attempts": []any{pageMap{"source": "process-memory", "status": "PARTIAL_ITEMS"}}, "missing": []string{"fingerprint"}, "items": []any{it}})
	}
	if id == "poe2/stash-move" {
		if fmt.Sprint(q["x"]) != "845" && fmt.Sprint(q["x"]) != "440" {
			return nil, errors.New("wrong hover")
		}
		return json.RawMessage(`{}`), nil
	}
	if id == "poe2/stash-page-memory" && q["inspectAt"] != nil {
		v.reads++
		it["identification"] = "IDENTIFIED"
		if v.changed {
			it["metadataKey"] = "Other"
		}
		return json.Marshal(pageMap{"processId": 42, "status": "PARTIAL_ITEMS", "items": []any{it}})
	}
	return v.visibleCaller.Call(ctx, id, q)
}
func TestPOE2VisibleInspect(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/snapshot")
	p, e := Load(root)
	if e != nil {
		t.Fatal(e)
	}
	for _, changed := range []bool{false, true} {
		v := &inspectCaller{changed: changed}
		r := &fixtureReporter{}
		_, err := (Runner{}).Run(context.Background(), p, pageMap{"expectedProcessId": 42, "modifier": "WIN_AS_CTRL", "visibleContent": true}, v, r)
		if v.reads != 1 || (err != nil) != changed || (changed && !strings.Contains(err.Error(), "SNAPSHOT_TIP_ITEM_CHANGED")) {
			t.Fatal(err, v.reads)
		}
	}
}

type nameDeck struct {
	visibleDeck
	probes int
}

func (v *nameDeck) Call(ctx context.Context, id string, q pageMap) (json.RawMessage, error) {
	if id == "poe2/stash-move" {
		if fmt.Sprint(q["x"], "/", q["y"]) != "90/461" && fmt.Sprint(q["x"], "/", q["y"]) != "440/1136" {
			return nil, errors.New("bad tablet position")
		}
		return json.RawMessage(`{}`), nil
	}
	tip := id == "poe2/stash-page-memory" && q["inspectAt"] != nil
	if tip {
		if v.section != 2 || fmt.Sprint(q["section"]) != "2" {
			return nil, errors.New("wrong section")
		}
		v.probes++
		id = "poe2/stash-page-read"
		q = pageMap{"mode": "MEMORY_ONLY"}
	}
	data, err := v.visibleDeck.Call(ctx, id, q)
	if err != nil || id != "poe2/stash-page-read" || v.section != 2 {
		return data, err
	}
	var res pageMap
	if e := json.Unmarshal(data, &res); e != nil {
		return nil, e
	}
	it := res["items"].([]any)[0].(pageMap)
	it["identification"] = "IDENTIFIED"
	it["baseName"] = "石板"
	it["rarity"] = "MAGIC"
	it["affixes"] = []any{pageMap{"id": "Alpha", "rolls": []int{7}, "group": "explicit"}}
	if tip {
		res["lines"] = []string{"完整的石板"}
		if v.fault == "drift" {
			res["special"].(pageMap)["page"] = 2
		}
	}
	return json.Marshal(res)
}
func TestVisibleNameDeck(t *testing.T) {
	pkg := loadPoE2Stream(t, "snapshot")
	for _, c := range []struct {
		fault  string
		lo     int
		probes int
	}{{"", 6, 0}, {"", 8, 1}, {"drift", 8, 1}} {
		v := &nameDeck{visibleDeck: visibleDeck{section: 1, fault: c.fault}}
		q := pageMap{"expectedProcessId": 42, "modifier": "CTRL", "visibleContent": true, "nameCoverage": pageMap{"Alpha": []any{0, c.lo, 10}}}
		report := &fixtureReporter{}
		_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, q, v, report)
		if v.probes != c.probes || (err != nil) != (c.fault == "drift") || (err != nil && !strings.Contains(err.Error(), "SNAPSHOT_TIP_DECK")) {
			t.Fatal(err, v)
		}
		if c.probes == 1 && err == nil {
			b, _ := json.Marshal(report.payloads)
			if !strings.Contains(string(b), "完整的石板") {
				t.Fatal("missing evidence", string(b))
			}
		}
	}
}

func TestVisibleInspectionScope(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/stash-page-memory")
	p, err := scriptpackage.Load(root, "poe2/stash-page-memory")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		surface, layout string
		section         int
		ok              bool
	}{
		{"BACKPACK", "", 0, true}, {"BACKPACK", "QUAD", 0, false}, {"SHOP", "", 0, false}, {"STASH", "FRAGMENTS", 2, true}, {"STASH", "FRAGMENTS", 3, false}, {"STASH", "NORMAL", 0, true}, {"STASH", "QUAD", 0, true}, {"STASH", "GEMS_VISIBLE", 0, false}} {
		q := pageMap{"expectedProcessId": 42, "surface": c.surface, "details": true, "inspectAt": pageMap{"row": 1, "column": 1}}
		if c.layout != "" {
			q["layout"] = c.layout
		}
		if c.section != 0 {
			q["section"] = c.section
		}
		if e := p.ValidateInputs(q); (e == nil) != c.ok {
			t.Fatal(q, e)
		}
	}
}

func syntheticBag(keyboard, side bool) *pageMemory {
	m := syntheticPage(1, "")
	f := m.fields
	for i, path := range [][]int{{36, 5, 39}, {22, 2, 1, 0, 0, 0, 0, 2}} {
		v := 0x400000
		for j, index := range path {
			n := 0x600000 + i*0x100000 + j*4096
			f[v+index*8], f[n+8], f[n+360] = n, n, 0
			if !(i == 0 && keyboard || i == 1 && side) {
				f[n+16], f[n+24] = 0, 0
				break
			}
			v = n + 0x50000
			f[n+360], f[n+16] = 2048, v
			if j+1 < len(path) {
				f[n+24] = v + (path[j+1]+1)*8
			} else {
				f[n+24], f[v] = v+8, 0x500000
			}
			if i == 1 && j >= 6 {
				f[n+256], f[n+260], f[n+624], f[n+628] = 10, 10, 953-(j-6)*20, 409-(j-6)*20
			}
		}
	}
	u := 1400.0 / 18
	f[0x500100], f[0x500104], f[0x500270], f[0x500274] = 10*u, 0, 2*u, 2*u
	f[0x800128] = 0x900000
	for _, v := range []int{0x800010, 0x900028} {
		f[v], f[v+8], f[v+16] = 0, 0, 0
	}
	return m
}

func TestReadVisibleBackpack(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	p, err := Load(filepath.Join(root, "stash-page-read"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := scriptpackage.Load(filepath.Join(root, "stash-page-memory"), "poe2/stash-page-memory")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		k, s bool
		want string
	}{
		{"keyboard", true, false, "PARTIAL_ITEMS"}, {"side", false, true, "PARTIAL_ITEMS"}, {"absent", false, true, "PARTIAL_ITEMS"}, {"hidden", false, false, "NO_VISIBLE_ITEMS"}, {"both", true, true, "PAGE_BAG_AMBIGUOUS"}, {"wrong", false, true, "PAGE_BAG_FRAME"}, {"legacy", false, true, "PARTIAL_ITEMS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := syntheticBag(tc.k, tc.s)
			if tc.name == "absent" {
				m.fields[0x300018] = 0x400000 + 23*8
			}
			if tc.name == "wrong" {
				m.fields[0x707270] = 800
			}
			c := &pageCaller{memory: m, pkg: pkg}
			q := pageMap{"expectedProcessId": 42, "surface": "BACKPACK", "details": true, "visibleBag": true}
			if tc.name == "legacy" {
				delete(q, "visibleBag")
			}
			if tc.name == "hidden" {
				q["mode"] = "MEMORY_ONLY"
			}
			raw, err := (Runner{}).Run(context.Background(), p, q, c, &fixtureReporter{})
			if !strings.Contains(string(raw)+fmt.Sprint(err), tc.want) || len(c.ids) != 1 || tc.want == "PARTIAL_ITEMS" && (err != nil || !strings.Contains(string(raw), `"column":11`)) {
				t.Fatal(string(raw), err, c.ids)
			}
		})
	}
}

func TestPassiveItemReadsNeverCheckKeyboard(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	p, err := Load(filepath.Join(root, "stash-page-read"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := scriptpackage.Load(filepath.Join(root, "stash-page-memory"), "poe2/stash-page-memory")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []string{"empty", "signature", "tooltip", "owner", "side", "focus", "missing-focus", "focus-changed", "placeholder"} {
		t.Run(test, func(t *testing.T) {
			m := syntheticBag(false, true)
			f := m.fields
			f[0x700168], f[0x500168] = 0, 0
			q := pageMap{"expectedProcessId": 42, "surface": "BACKPACK", "details": true}
			want := "PARTIAL_ITEMS"
			switch test {
			case "empty":
				f[0x707018] = f[0x707010]
				want = "NO_VISIBLE_ITEMS"
			case "signature":
				m.fault = "signature"
				want = "NO_SIGNATURE"
			case "placeholder":
				f[0x5004e0] = 0
				want = "NO_VISIBLE_ITEMS"
			case "tooltip", "owner", "focus", "missing-focus", "focus-changed":
				q["inspectAt"] = pageMap{"row": 1, "column": 11}
				f[0x500120], f[0x500128], f[0x650000] = 0x650000, 0x650008, 0x660000
				f[0x660008], f[0x6600b8] = 0x660000, 0x500000
				f[0x660010], f[0x660018] = 0, 0
				f[0x660358], f[0x660368], f[0x660370] = "42006F0077000000", 3, 7
				want = `"lines":["Bow"]`
				if strings.Contains(test, "focus") {
					delete(q, "inspectAt")
					q["inspectFocused"] = true
					f[0x707340] = 0x500000
					if test == "missing-focus" {
						f[0x707340] = 0x501000
						want = `"lines":[]`
					}
					if test == "focus-changed" {
						m.fault = test
					}
				}
				if test == "owner" {
					f[0x6600b8] = 0x501000
					want = `"lines":[]`
				}
			}
			c := &pageCaller{memory: m, pkg: pkg}
			raw, err := (Runner{}).Run(context.Background(), p, q, c, &fixtureReporter{})
			if test == "focus-changed" {
				if err == nil || !strings.Contains(err.Error(), "PAGE_CHANGED") || len(c.ids) != 1 {
					t.Fatal(err, c.ids)
				}
				return
			}
			if test == "focus" && !strings.Contains(string(raw), `"focusedAt"`) {
				t.Fatal(string(raw), err)
			}
			if err != nil || !strings.Contains(string(raw), want) || fmt.Sprint(c.ids) != "[poe2/stash-page-memory]" {
				t.Fatal(string(raw), err, c.ids)
			}
		})
	}
}
