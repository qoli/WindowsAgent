package streamaction

import (
	"context"
	"encoding/json"
	"github.com/qoli/WindowsAgent/internal/puredecision"
	"github.com/qoli/WindowsAgent/internal/scriptpackage"
	"path/filepath"
	"testing"
)

type locateFixture struct{ lines []snapshotObject }

func (v locateFixture) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	raw, err := (&vendorUI{}).Call(ctx, id, in)
	if err != nil {
		return nil, err
	}
	var o snapshotObject
	if err = json.Unmarshal(raw, &o); err != nil {
		return nil, err
	}
	o["regions"] = v.lines
	return json.Marshal(o)
}
func TestPoE2LocateText(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/locate-text")
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	weak := textBox(15, 31, 110, "再会")
	weak["recognitionConfidence"] = 0.60
	for _, tc := range []struct {
		label string
		lines []snapshotObject
		want  string
	}{
		{"再會", []snapshotObject{textBox(15, 31, 110, " 再　会 ")}, "FOUND"},
		{"再會", []snapshotObject{weak}, "UNCERTAIN"},
		{"再會", []snapshotObject{weak, weak}, "AMBIGUOUS"},
		{"再會", []snapshotObject{textBox(15, 31, 110, "再會吧")}, "MISSING"},
		{"再會", []snapshotObject{textBox(500, 31, 110, "再會")}, ""},
	} {
		out, err := (Runner{}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": 7, "region": "DIALOGUE", "targets": []any{tc.label}}, locateFixture{tc.lines}, &fixtureReporter{})
		if tc.want == "" {
			if err == nil {
				t.Fatal("accepted invalid crop")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		var r struct {
			Matches []struct {
				State string
				Box   *struct{ X, Y int }
			}
		}
		if json.Unmarshal(out, &r) != nil || len(r.Matches) != 1 || r.Matches[0].State != tc.want {
			t.Fatalf("expected %s: %s", tc.want, out)
		}
		b := r.Matches[0].Box
		if tc.want == "FOUND" {
			if b == nil || b.X != 1173 || b.Y != 541 {
				t.Fatalf("wrong center %s", out)
			}
		} else if b != nil {
			t.Fatal("unsafe selection")
		}
	}
}

func TestPoE2LocateTextShortLine(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/short-line-crop")
	p, err := scriptpackage.Load(root, "poe2/short-line-crop")
	if err != nil {
		t.Fatal(err)
	}
	if err = puredecision.Validate(p); err != nil {
		t.Fatal(err)
	}
	line := textBox(332, 292, 38, "再管")
	for _, tc := range []struct {
		lines  []snapshotObject
		reason string
	}{
		{[]snapshotObject{textBox(210, 255, 121, "購買或販賣物品"), line}, "SHORT_LINE"},
		{[]snapshotObject{line, line}, "AMBIGUOUS"},
		{[]snapshotObject{textBox(15, 5, 38, "再會")}, "NO_SHORT_LINE"},
	} {
		raw, err := json.Marshal(snapshotObject{"window": snapshotObject{"width": 408, "height": 360}, "parameters": snapshotObject{}, "candidates": tc.lines})
		var in snapshotObject
		if err != nil || json.Unmarshal(raw, &in) != nil {
			t.Fatal("fixture")
		}
		out, err := puredecision.Run(context.Background(), p, in)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Reason      string
			RegionIndex int
			Crop        *struct{ X, Y, W, H int }
		}
		if json.Unmarshal(out, &got) != nil || got.Reason != tc.reason {
			t.Fatalf("%s: %s", tc.reason, out)
		}
		if tc.reason == "SHORT_LINE" && (got.RegionIndex != 1 || got.Crop == nil || got.Crop.X != 328 || got.Crop.Y != 290 || got.Crop.W != 47 || got.Crop.H != 35) {
			t.Fatal(string(out))
		}
	}
}
