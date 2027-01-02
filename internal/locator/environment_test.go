package locator

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagedWorkerCommands(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", base)
	t.Setenv("HF_HOME", "")
	for tool, name := range map[string]string{Text: "ocr", Object: "sam", containerWorker: "dino"} {
		dir := filepath.Join(base, "windowsagent", "Tools", "realtime-action", "cache", "locators", name)
		if _, err := workerCommand(tool, "", ""); err == nil || !strings.Contains(err.Error(), "LOCATE_WORKER_START") {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "bin"), 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "bin", "python")
		if err := os.WriteFile(path, []byte("stub"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "hf-home"), []byte(base), 0600); err != nil {
			t.Fatal(err)
		}
		cmd, err := workerCommand(tool, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if cmd.Path != path || !strings.HasPrefix(strings.Join(cmd.Args[1:], " "), "-E -s -B -u -m tools.realtime_action.locator "+tool+" ") {
			t.Fatal(cmd)
		}
		if (tool != Text) != strings.Contains(strings.Join(cmd.Env, "\n"), "HF_HOME="+base) {
			t.Fatal(tool)
		}
	}
}

func TestExplicitWorkerInterpreterBypassesManagedEnvironment(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "relative")
	cmd, err := workerCommand(Object, "/custom/python", "/model")
	if err != nil || cmd.Path != "/custom/python" || cmd.Args[len(cmd.Args)-1] != "/model" {
		t.Fatal(cmd, err)
	}
}
