package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/ocrregionsaction"
)

type labelCropFixture struct {
	action string
	height int
	lines  []snapshotObject
}

func (f labelCropFixture) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if id != f.action {
		return nil, fmt.Errorf("unexpected OCR call %q", id)
	}
	raw, err := (locateFixture{f.lines}).Call(ctx, "poe2/nameplate-text", in)
	if err != nil {
		return nil, err
	}
	var o snapshotObject
	if err = json.Unmarshal(raw, &o); err != nil {
		return nil, err
	}
	o["evidence"].(snapshotObject)["image"] = snapshotObject{"width": 640, "height": f.height}
	return json.Marshal(o)
}

func TestPoE2LabelCropEdges(t *testing.T) {
	root, err := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/locate-text")
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		region, action, target string
		height, x, y           int
	}{
		{"STASH_LABELS", "poe2/stash-label", "倉庫", 408, 960, 280},
		{"LOWER_NAMEPLATES", "poe2/lower-nameplate-text", "多里亞尼", 240, 1920, 912},
	} {
		full := textBox(100, 60, 56, tc.target)
		left := textBox(0, 60, 56, tc.target)
		for _, test := range []struct {
			name, want string
			lines      []snapshotObject
		}{
			{"interior", "FOUND", []snapshotObject{full}},
			{"left", "UNCERTAIN", []snapshotObject{left}},
			{"right", "UNCERTAIN", []snapshotObject{textBox(583, 60, 56, tc.target)}},
			{"top", "UNCERTAIN", []snapshotObject{textBox(100, 0, 56, tc.target)}},
			{"bottom", "UNCERTAIN", []snapshotObject{textBox(100, tc.height-31, 56, tc.target)}},
			{"duplicate", "AMBIGUOUS", []snapshotObject{full, left}},
			{"guild", "MISSING", []snapshotObject{textBox(100, 60, 112, "公会仓库")}},
		} {
			t.Run(tc.region+"/"+test.name, func(t *testing.T) {
				in := snapshotObject{"region": tc.region, "targets": []any{tc.target}, "expectedProcessId": 7}
				out, err := (Runner{}).Run(context.Background(), pkg, in, labelCropFixture{tc.action, tc.height, test.lines}, &fixtureReporter{})
				if err != nil {
					t.Fatal(err)
				}
				var r struct {
					Matches []struct {
						State string
						Box   *struct{ X, Y int }
					}
					Lines []snapshotObject
				}
				if err = json.Unmarshal(out, &r); err != nil || len(r.Matches) != 1 || len(r.Lines) != len(test.lines) {
					t.Fatalf("invalid result %s", out)
				}
				m := r.Matches[0]
				if m.State != test.want || (m.Box != nil) != (test.want == "FOUND") {
					t.Fatalf("want %s, got %s", test.want, m.State)
				}
				if m.Box != nil && (m.Box.X != tc.x+128 || m.Box.Y != tc.y+75) {
					t.Fatal("wrong native centre")
				}
			})
		}
	}
}

func TestPoE2LabelPreprocessingContract(t *testing.T) {
	root, err := filepath.Abs("../../Rules/PathOfExileSteam.exe")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"stash-label", "stash-label-wide", "stash-label-low", "nameplate-text", "lower-nameplate-text", "vendor-dialogue", "vendor-gold", "vendor-price-top", "vendor-price-bottom"} {
		dir := filepath.Join(root, "Actions", name)
		cfg, err := ocrregionsaction.LoadForRule(dir, root)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if cfg.FX != nil {
			t.Fatalf("%s: expected original pixels", name)
		}
		if name != "vendor-dialogue" {
			continue
		}
		if cfg.LineRefinement == nil || cfg.LineRefinement.DecisionActionID != "poe2/short-line-crop" || cfg.LineRefinement.RuntimeProfile != "ocr/w480" {
			t.Fatal("missing same-frame short line route")
		}
		tmp := t.TempDir()
		for _, file := range []string{cfg.InputSchema, cfg.OutputSchema, "manifest.json"} {
			data, err := os.ReadFile(filepath.Join(dir, file))
			if err != nil {
				t.Fatal(err)
			}
			if file == "manifest.json" {
				data = []byte(strings.Replace(string(data), "{", `{"preprocessing":{"detection":[{"filter":"mask.fx","backend":"auto"}]},`, 1))
			}
			if err = os.WriteFile(filepath.Join(tmp, file), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := ocrregionsaction.LoadForRule(tmp, root); err == nil || !strings.Contains(err.Error(), "backend") {
			t.Fatalf("expected explicit backend rejection, got %v", err)
		}
	}
}
