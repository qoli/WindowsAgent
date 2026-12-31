package scriptrunner

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

type diagnosticFrameBroker struct {
	keyboardFrameBroker
	foreign bool
}

func (b *diagnosticFrameBroker) Call(ctx context.Context, ns, op string, args map[string]any) (any, error) {
	batch, err := b.keyboardFrameBroker.Call(ctx, ns, op, args)
	if err == nil && b.foreign {
		batch.(map[string]any)["frame"].(map[string]any)["foreground"].(map[string]any)["executableName"] = "other.exe"
	}
	return batch, err
}

func TestKeyboardFrameDiagnostics(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/inventory-grid")
	pkg, err := scriptpackage.Load(root, "poe2/inventory-grid")
	if err != nil {
		t.Fatal(err)
	}
	type result struct{ Cells, Times, Diagnostics []string }
	read := func(ref, bad string) result {
		t.Helper()
		b := &diagnosticFrameBroker{foreign: bad == "foreground"}
		r, e := New(b)
		if e != nil {
			t.Fatal(e)
		}
		args := map[string]any{"layout": "KEYBOARD_FRAME", "expectedProcessId": 7, "after": "2025-12-31T23:59:59Z"}
		if ref != "" {
			args["diagnoseAgainst"] = ref
		}
		switch bad {
		case "pid":
			args["expectedProcessId"] = 8
		case "time":
			args["after"] = "2026-01-01T00:00:00Z"
		case "layout":
			args["layout"] = "KEYBOARD"
		case "unpinned":
			delete(args, "after")
		}
		data, e := r.Run(context.Background(), pkg, args)
		if bad != "" {
			if e == nil || len(data) > 0 {
				t.Fatal(bad, string(data))
			}
			return result{}
		}
		var got result
		if e != nil || json.Unmarshal(data, &got) != nil || len(got.Cells) != 60 || len(got.Times) != 1 || b.batches != 1 || b.calls != 6 || len(data) > 4096 {
			t.Fatal(e, string(data), b.batches, b.calls)
		}
		if got.Diagnostics == nil && strings.Contains(string(data), "diagnostics") {
			t.Fatal(string(data))
		}
		return got
	}
	orig := read("", "")
	if orig.Diagnostics != nil {
		t.Fatal(orig)
	}
	var s strings.Builder
	for _, v := range orig.Cells {
		s.WriteByte(v[0])
	}
	if match := read(s.String(), ""); !reflect.DeepEqual(match, orig) {
		t.Fatal(match)
	}
	for _, tc := range []struct {
		ref  string
		want []string
	}{
		{strings.Repeat("E", 60), []string{"R1C1@1731,816:COLOUR:0/180/0/180", "R3C1@1731,956:UNKNOWN:0/180/180/0", "R5C12@2503,1096:COLOUR:0/180/0/180"}},
		{strings.Repeat("O", 60), []string{"R1C2@1801,816:EMPTY:30/120/0/0", "R1C3@1871,816:EMPTY:30/120/0/0", "R1C4@1942,816:EMPTY:30/120/0/0", "R1C5@2012,816:EMPTY:30/120/0/0"}},
	} {
		got := read(tc.ref, "")
		if !reflect.DeepEqual(got.Diagnostics, tc.want) {
			t.Fatal(got.Diagnostics)
		}
		got.Diagnostics = nil
		if !reflect.DeepEqual(got, orig) {
			t.Fatal("reference changed classification")
		}
	}
	for _, bad := range []string{"foreground", "pid", "time", "layout", "unpinned"} {
		read(s.String(), bad)
	}
	read(s.String()[:59], "short")
	read(strings.Repeat("X", 60), "invalid")
}
