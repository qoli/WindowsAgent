package rules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestObservationRequiresInstalledRule(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Rules")
	id := "Other Game.exe"
	generation := strings.Repeat("a", 64)
	dir := filepath.Join(root, id, "versions", generation)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	idx := EmptyIndex()
	idx.Rules[id] = Activation{Generation: generation, DeploymentID: strings.Repeat("b", 32), InstalledAt: time.Now().UTC(), Source: Source{GitRevision: strings.Repeat("c", 40)}}
	data, err := json.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(root, ActiveFile)
	if err = os.WriteFile(index, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, id string
		valid    bool
	}{
		{index, "OTHER GAME.EXE", true},
		{filepath.Join(root, id, "VisualLog", "config.json"), "", true},
		{index, "Missing.exe", false},
		{filepath.Join(dir, "VisualLog", "config.json"), "", false},
		{index, "", false},
	} {
		got, owner, err := ResolveConfig(tc.name, tc.id, "VisualLog")
		if (err == nil) != tc.valid || tc.valid && (owner != id || filepath.Base(got) != generation) {
			t.Fatalf("%+v got %q %q %v", tc, got, owner, err)
		}
	}
}
