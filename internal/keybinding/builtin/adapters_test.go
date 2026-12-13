package builtin

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/qoli/WindowsAgent/internal/config"
	"github.com/qoli/WindowsAgent/internal/keybinding/frontier"
)

func TestBindingOptionsAndInspectionUseTheSameSources(t *testing.T) {
	root := t.TempDir()
	defaultRoot := filepath.Join(root, "Frontier Developments", "Elite Dangerous", "Options", "Bindings")
	custom := filepath.Join(root, "Bindings Override")
	for _, tc := range []struct {
		name string
		args []string
		path string
	}{
		{"default", nil, defaultRoot},
		{"empty", []string{"--frontier-bindings-root", ""}, defaultRoot},
		{"override", []string{"--frontier-bindings-root", custom}, custom},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.MkdirAll(tc.path, 0700); err != nil {
				t.Fatal(err)
			}
			for name, body := range map[string]string{"StartPreset.4.start": tc.name, tc.name + ".binds": `<Root PresetName="` + tc.name + `"><Select><Primary Device="Keyboard" Key="Key_Space"/></Select></Root>`} {
				if err := os.WriteFile(filepath.Join(tc.path, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var options Options
			if _, err := config.Parse(tc.args, root, options.RegisterFlags); err != nil {
				t.Fatal(err)
			}
			registry, err := options.Registry()
			if err != nil {
				t.Fatal(err)
			}
			m, err := registry.Resolve(context.Background(), frontier.Source, frontier.RuleID, []string{"Select"})
			if err != nil || m.Evidence["activePreset"] != tc.name {
				t.Fatalf("configured resolution=%+v err=%v", m, err)
			}
		})
	}
	var invalid Options
	if _, err := config.Parse([]string{"--frontier-bindings-root", "relative"}, root, invalid.RegisterFlags); err != nil {
		t.Fatal(err)
	}
	if _, err := invalid.Registry(); err == nil {
		t.Fatal("accepted relative binding root")
	}
	catalog, err := (Options{}).Registry()
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Check(frontier.Source, frontier.RuleID); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Resolve(context.Background(), frontier.Source, frontier.RuleID, []string{"Select"}); err == nil {
		t.Fatal("offline registry read user files")
	}
}
