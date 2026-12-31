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
		b + 8192: 0x200000, 0x200010: 0x210000, 0x210000: 0x220000, 0x220308: 0x300000}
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
	case "overlap":
		f[0x501100] = f[0x500100]
	case "duplicate":
		f[0x5014e0] = f[0x5004e0]
	case "oversize":
		f[0x30a018] = 0x414000 + 577*8
	case "bad-list":
		f[0x30a018] = 0x414009
	case "ancestor":
		f[0x301168] = 0
	case "hidden":
		f[0x501168] = 0
		delete(f, 0x5014e0)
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
	if ns != "memory" || m.calls > 128 {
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
			if m.fault == "moved" && m.roots == 2 && a == 0x500100 {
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
		"oversize": "PAGE_VECTOR", "bad-list": "PAGE_POINTER", "budget": "MEMORY_LIMIT", "permission": "DENIED",
		"pid": "PAGE_PID", "ambiguous": "PAGE_AMBIGUOUS", "truncated": "PAGE_SHORT_BATCH", "overlap": "PAGE_OVERLAP",
		"duplicate": "PAGE_DUPLICATE_ENTITY", "ancestor": "PAGE_PATH", "size": "PAGE_EXTENT", "moved": "PAGE_CHANGED",
		"key": "PAGE_KEY_LENGTH", "switch": "PAGE_BINDING", "stale": "PAGE_TIME",
	}
	for _, tc := range []struct {
		fault, mode, status string
		n                   int
	}{
		{"adjacent", "", "PARTIAL_ITEMS", 2},
		{"full", "MEMORY_ONLY", "PARTIAL_ITEMS", 576},
		{"hidden", "", "PARTIAL_ITEMS", 2},
		{"scale", "MEMORY_ONLY", "AMBIGUOUS_SCALE", 2},
		{"empty", "", "OCCUPANCY_ONLY", 0},
		{"signature", "", "OCCUPANCY_ONLY", 2},
		{"normal", "SCREEN_ONLY", "OCCUPANCY_ONLY", 2},
		{"empty", "MEMORY_ONLY", "NO_VISIBLE_ITEMS", 0},
		{"switch", "SCREEN_ONLY", "", 2},
		{"stale", "SCREEN_ONLY", "", 2},
		{"oversize", "", "", 2}, {"budget", "", "", 2}, {"scale", "", "OCCUPANCY_ONLY", 2}, {"pid", "", "", 2},
		{"ambiguous", "", "", 2},
		{"permission", "", "", 2},
		{"truncated", "", "", 2},
		{"overlap", "", "", 2},
		{"duplicate", "", "", 2},
		{"ancestor", "", "", 2},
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
				if tc.fault == "hidden" {
					want--
				}
				if len(items) != want || c.memory.roots != 2 {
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
