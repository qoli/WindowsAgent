package ruledeploy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rulepackage"
	"github.com/qoli/WindowsAgent/internal/rules"
)

func TestMigrationIsAnAllRulePreflight(t *testing.T) {
	for _, bad := range []bool{false, true} {
		t.Run(map[bool]string{true: "last-rule-invalid", false: "verified"}[bad], func(t *testing.T) {
			e := testEngine(t)
			must(t, os.Remove(filepath.Join(e.root, rules.ActiveFile)))
			tx, err := ID()
			must(t, err)
			stageDir, err := e.Stage(tx)
			must(t, err)
			req := Migration{ID: tx, Rules: map[string]string{}}
			for _, id := range []string{"A.exe", "B.exe"} {
				c := testCandidate(t, id, "original", "")
				legacy := strings.Replace(string(c.Files["rule.json"]), `"schemaVersion":7`, `"schemaVersion":6,"skills":{}`, 1)
				if id == "B.exe" && bad {
					legacy = strings.Replace(legacy, "original", "modified", 1)
				}
				must(t, os.Mkdir(filepath.Join(e.root, id), 0700))
				must(t, os.WriteFile(filepath.Join(e.root, id, "rule.json"), []byte(legacy), 0600))
				dir := filepath.Join(stageDir, id)
				must(t, os.MkdirAll(dir, 0700))
				must(t, rulefs.WriteJSON(filepath.Join(dir, "manifest.json"), c.Manifest))
				must(t, os.WriteFile(filepath.Join(dir, "rule.json"), c.Files["rule.json"], 0600))
				req.Rules[id] = ManifestHash(c.Manifest)
			}
			file := filepath.Join(stageDir, "migration.json")
			must(t, rulefs.WriteJSON(file, req))
			raw, err := os.ReadFile(file)
			must(t, err)
			digest := ruleinventory.Hash(raw)
			if _, err = e.PrepareMigration(tx, strings.Repeat("f", 64), false); err == nil {
				t.Fatal("ignored hash")
			}
			result, err := e.PrepareMigration(tx, digest, false)
			if _, statErr := os.Stat(filepath.Join(e.root, rules.ActiveFile)); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatal("published during preflight")
			}
			if bad {
				if err == nil || !strings.Contains(err.Error(), "differs") {
					t.Fatal(err)
				}
				for _, name := range []string{"receipts", "manifests"} {
					items, err := os.ReadDir(filepath.Join(e.meta, name))
					must(t, err)
					if len(items) > 0 {
						t.Fatal("partial preparation", items)
					}
				}
				return
			}
			must(t, err)
			rechecked, err := e.PrepareMigration(tx, digest, true)
			must(t, err)
			if rechecked.IndexSHA256 != result.IndexSHA256 {
				t.Fatal("prepared selection changed")
			}
			previous := filepath.Join(e.meta, "migrations", tx, "previous")
			must(t, os.Rename(e.root, previous))
			must(t, os.Rename(filepath.Join(filepath.Dir(previous), "next"), e.root))
			_, err = e.VerifyMigration(tx, result.IndexSHA256)
			must(t, err)
			for id, a := range result.Rules {
				r, err := e.Receipt(a.DeploymentID)
				must(t, err)
				if r.State != Verified || !r.Restarted || !r.LiveVerified || id != r.RuleID {
					t.Fatal(r)
				}
			}
		})
	}
}

func TestScreenParserIgnoresRetiredGUIButRequiresIntactConsole(t *testing.T) {
	root := t.TempDir()
	pin := artifact{ArtifactID: "test", Filename: "model.onnx", SHA256: ruleinventory.Hash([]byte("model"))}
	dir := filepath.Join(root, "models", pin.ArtifactID)
	must(t, os.MkdirAll(dir, 0700))
	must(t, os.WriteFile(filepath.Join(dir, pin.Filename), []byte("model"), 0600))
	runtime := filepath.Join(root, "runtimes", rulepackage.ScreenParser)
	gui := filepath.Join(runtime, strings.Repeat("1", 64))
	must(t, os.MkdirAll(gui, 0700))
	must(t, rulefs.WriteJSON(filepath.Join(gui, "runtime-artifact.json"), map[string]string{"subsystem": "windows"}))
	if err := checkScreenParser(root, pin); err == nil {
		t.Fatal("GUI accepted")
	}
	code := []byte("console fixture")
	sha := ruleinventory.Hash(code)
	console := filepath.Join(runtime, sha)
	must(t, os.MkdirAll(console, 0700))
	exe := filepath.Join(console, "ScreenParser.DirectML.exe")
	must(t, os.WriteFile(exe, code, 0600))
	must(t, rulefs.WriteJSON(filepath.Join(console, "runtime-artifact.json"), map[string]any{
		"architecture": "win-x64", "runtimeId": rulepackage.ScreenParser, "sha256": sha, "subsystem": "console", "filename": filepath.Base(exe),
		"selfContained": true, "targetFramework": "net8.0-windows", "onnxRuntimeDirectML": "1.24.4", "schemaVersion": 1, "bytes": len(code)}))
	must(t, checkScreenParser(root, pin))
	must(t, os.WriteFile(exe, []byte("altered"), 0600))
	if err := checkScreenParser(root, pin); err == nil {
		t.Fatal("corrupt console accepted")
	}
}
