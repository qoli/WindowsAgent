package installerscripts

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/rules"
)

func TestSyncRuleWithSkillsAndInternalActions(t *testing.T) {
	root := t.TempDir()
	src, dest := filepath.Join(root, "Example.exe"), filepath.Join(root, "Rules")
	script := filepath.Join(root, "sync.ps1")
	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(script, SyncWindowsAgentRule)
	write(filepath.Join(src, "AGENTS.md"), "Example")
	write(filepath.Join(src, "Actions", "inspect", "manifest.json"), "{}")
	write(filepath.Join(src, "Skills", "example", "SKILL.md"), "---\nname: example\ndescription: Inspect an export.\n---\nRead the export.")
	const descriptor = `{
		"schemaVersion":6,"description":"Example","skills":["Skills/example"],
		"runtimeProfiles":{},"registrations":{},"ephemeralActionSequence":{"allowedActions":[]},
		"actions":{"example/inspect":{"path":"Actions/inspect","runtime":"windows-observation-v1",
			"exposure":"internal","execution":{"completion":"return"},"registrableAs":[]}}
	}`
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	for _, tc := range []struct{ descriptor, rejection string }{
		{descriptor, ""},
		{strings.Replace(descriptor, "Skills/example", "Skills/missing", 1), "Missing registered Skill guide"},
		{strings.Replace(descriptor, "internal", "invalid", 1), "invalid exposure"},
	} {
		write(filepath.Join(src, "rule.json"), tc.descriptor)
		out, err := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
			"-File", script, "-SourceRulePath", src, "-DestinationRulesDir", dest).CombinedOutput()
		if (err != nil) != (tc.rejection != "") || !strings.Contains(string(out), tc.rejection) {
			t.Fatalf("sync result %v: %s", err, out)
		}
	}
	store, err := rules.New(dest)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := store.ReadSkills("Example.exe")
	if err != nil || len(entries) != 1 || entries[0].Description != "Inspect an export." {
		t.Fatalf("invalid publication after sync: %+v %v", entries, err)
	}
}
