//go:build windows

package runtimeacceptance

import (
	"context"
	"errors"
	"github.com/qoli/WindowsAgent/internal/ruledeploy"
	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The temporary Rule declares no screen, input, memory or file access.
// The only Observation runs a constant in the signed-in desktop session.
const descriptor = `{
  "schemaVersion":7,"description":"Runtime acceptance","runtimeProfiles":{},
  "actions":{
    "test/unknown":{"path":"Actions/unknown","runtime":"unregistered-v1","execution":{"completion":"return"},"registrableAs":[]},
    "test/external":{"path":"Actions/external","runtime":"screenparser-onnx-dml-v1","execution":{"completion":"return"},"registrableAs":[]},
    "test/status":{"path":"Actions/status","runtime":"windows-observation-v1","execution":{"completion":"return"},"registrableAs":[]},
    "test/wait":{"path":"Actions/wait","runtime":"windows-streaming-action-v1","execution":{"completion":"stream","lifecycle":"linear","interruptible":true},"registrableAs":[]}
  },
  "ephemeralActionSequence":{"allowedActions":["test/wait","test/status"]},
  "registrations":{}
}`

const constant = `def main(ctx):
    return {"ok": True}
`

func (f *fixture) seedRule(t *testing.T, rule string) (string, string) {
	t.Helper()
	root := filepath.Join(f.root, "source", rule)
	write(t, filepath.Join(root, "rule.json"), descriptor)
	// These entries must be discoverable and rejected before package loading.
	requireOK(t, os.MkdirAll(filepath.Join(root, "Actions", "unknown"), 0700))
	requireOK(t, os.MkdirAll(filepath.Join(root, "Actions", "external"), 0700))
	status := filepath.Join(root, "Actions", "status")
	wait := filepath.Join(root, "Actions", "wait")
	for _, dir := range []string{status, wait} {
		write(t, filepath.Join(dir, "in.json"), `{"type":"object","additionalProperties":false}`)
		write(t, filepath.Join(dir, "out.json"), `{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}},"additionalProperties":false}`)
	}
	write(t, filepath.Join(status, "main.star"), constant)
	write(t, filepath.Join(status, "manifest.json"), `{
        "schemaVersion":2,"version":1,"title":"Constant","entrypoint":"main.star","runtimePackageVersion":1,
        "inputSchema":"in.json","outputSchema":"out.json","files":["main.star","in.json","out.json"],
        "permissions":{},"limits":{"wallTimeMs":3000,"maxSteps":2000,"maxResultBytes":1024,"maxLogBytes":1024}
    }`)
	write(t, filepath.Join(wait, "main.star"), `def main(ctx):
    stream.emit(type="action.ready", payload={})
    task.sleep(milliseconds=250)
    return {"ok": True}
`)
	write(t, filepath.Join(wait, "event.json"), `{"type":"object"}`)
	write(t, filepath.Join(wait, "manifest.json"), `{
        "schemaVersion":1,"version":1,"title":"Wait","entrypoint":"main.star","runtimePackageVersion":1,
        "inputSchema":"in.json","outputSchema":"out.json","eventSchema":"event.json",
        "files":["main.star","in.json","out.json","event.json"],
        "limits":{"maxSteps":10000,"maxOutputBytes":4096,"maxEventBytes":4096,"maxSleepMs":3000}
    }`)
	f.publishRule(t, rule)
	return filepath.Join(root, "rule.json"), filepath.Join(status, "main.star")
}

// Publish an isolated fixture containing intentionally unsupported Actions.
// This tests runtime rejection and never touches the installed PC store.
func (f *fixture) publishRule(t *testing.T, id string) {
	t.Helper()
	dir := filepath.Join(f.root, "Rules")
	src := filepath.Join(f.root, "source", id)
	tree, err := ruleinventory.Scan(context.Background(), src, false, nil)
	requireOK(t, err)
	digest := ruleinventory.Digest(tree.Entries)
	dst := filepath.Join(dir, id, "versions", digest)
	requireOK(t, os.CopyFS(dst, os.DirFS(src)))
	index, err := rules.ReadIndex(dir)
	if errors.Is(err, os.ErrNotExist) {
		index = rules.EmptyIndex()
	} else {
		requireOK(t, err)
	}
	tx, err := ruledeploy.ID()
	requireOK(t, err)
	index.Rules[id] = rules.Activation{Generation: digest, DeploymentID: tx, InstalledAt: time.Now().UTC(), Source: rules.Source{GitRevision: strings.Repeat("a", 40)}}
	requireOK(t, rulefs.WriteJSON(filepath.Join(dir, rules.ActiveFile), index))
}

func (f *fixture) removeRule(t *testing.T, id string) {
	t.Helper()
	dir := filepath.Join(f.root, "Rules")
	idx, err := rules.ReadIndex(dir)
	requireOK(t, err)
	delete(idx.Rules, id)
	requireOK(t, rulefs.WriteJSON(filepath.Join(dir, rules.ActiveFile), idx))
}
