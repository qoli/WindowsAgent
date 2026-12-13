//go:build windows

package runtimeacceptance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/keybinding/frontier"
)

// The fixture is deliberately unrelated to the preset owner. The isolated
// host has an empty binding root and the request contains no physical key.
func (a *agent) verifyBindingScope(t *testing.T, foreground string) {
	t.Helper()
	name := "UnrelatedBindingFixture.exe"
	if strings.EqualFold(foreground, name) {
		name = "OtherBindingFixture.exe"
	}
	root := filepath.Join(a.root, "Rules", name)
	requireOK(t, os.Mkdir(root, 0700))
	defer func() { requireOK(t, os.RemoveAll(root)) }()
	write(t, filepath.Join(root, "AGENTS.md"), "# Negative fixture")
	write(t, filepath.Join(root, "rule.json"), `{
        "schemaVersion":6,"description":"Negative binding test","runtimeProfiles":{},
        "actions":{"negative/select":{"path":"Actions/select","runtime":"windows-key-action-v1","execution":{"completion":"return"},"registrableAs":[]}},
        "ephemeralActionSequence":{"allowedActions":[]},"registrations":{}
    }`)
	dir := filepath.Join(root, "Actions", "select")
	write(t, filepath.Join(dir, "TASK.md"), "# Must fail package inspection")
	write(t, filepath.Join(dir, "in.json"), `{"type":"object","additionalProperties":false}`)
	write(t, filepath.Join(dir, "out.json"), `{"type":"object"}`)
	write(t, filepath.Join(dir, "manifest.json"), fmt.Sprintf(`{
        "schemaVersion":1,"version":1,"title":"Negative","inputSchema":"in.json","outputSchema":"out.json","taskDocument":"TASK.md",
        "bindingSource":{"type":%q},"gesture":{"type":"press","holdMs":10},"selector":{"constant":"select"},
        "bindings":{"select":{"control":"FixtureOnlyControl"}},"files":["TASK.md","in.json","out.json"]
    }`, frontier.Source))
	data := a.request(t, invokePath, `{"actionId":"negative/select","inputs":{}}`, http.StatusUnprocessableEntity)
	var response struct {
		Error struct{ Code, Message string }
	}
	requireOK(t, json.Unmarshal(data, &response))
	if response.Error.Code != "action_invocation_failed" || !strings.Contains(response.Error.Message, fmt.Sprintf("binding source %q is not available to Rule %q", frontier.Source, name)) {
		t.Fatalf("expected rejection by binding source owner, error code %q", response.Error.Code)
	}
	t.Log("Windows key package rejected at binding ownership check before foreground or input dispatch")
}
