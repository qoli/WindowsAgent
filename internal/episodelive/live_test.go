package episodelive

import (
	"path/filepath"
	"testing"
)

func TestWorkspaceStateRoot(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "windowsagent")
	for _, suffix := range []string{"Tools/realtime-action/tmp/job/test-state", "Core/tmp/job", "Apps/example/tmp/job", "Rules/example.exe/tmp/job"} {
		t.Setenv("XDG_STATE_HOME", filepath.Join(root, suffix))
		if got, err := StateRoot(); err != nil || got != root {
			t.Fatal(suffix, got, err)
		}
	}
	independent := filepath.Join(base, "tmp", "test-state")
	t.Setenv("XDG_STATE_HOME", independent)
	if got, err := StateRoot(); err != nil || got != filepath.Join(independent, "windowsagent") {
		t.Fatal(got, err)
	}
}
