//go:build windows

package runtimeacceptance

import (
	"os"
	"path/filepath"
	"testing"
)

// The temporary Rule declares no screen, input, memory or file access.
// The only Observation runs a constant in the signed-in desktop session.
const descriptor = `{
  "schemaVersion":6,"description":"Runtime acceptance","runtimeProfiles":{},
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
	root := filepath.Join(f.root, "Rules", rule)
	write(t, filepath.Join(root, "rule.json"), descriptor)
	write(t, filepath.Join(root, "AGENTS.md"), "# Synthetic acceptance fixture")
	// These entries must be discoverable and rejected before package loading.
	requireOK(t, os.MkdirAll(filepath.Join(root, "Actions", "unknown"), 0700))
	requireOK(t, os.MkdirAll(filepath.Join(root, "Actions", "external"), 0700))
	status := filepath.Join(root, "Actions", "status")
	wait := filepath.Join(root, "Actions", "wait")
	for _, dir := range []string{status, wait} {
		write(t, filepath.Join(dir, "TASK.md"), "# Constant only")
		write(t, filepath.Join(dir, "in.json"), `{"type":"object","additionalProperties":false}`)
		write(t, filepath.Join(dir, "out.json"), `{"type":"object","required":["ok"],"properties":{"ok":{"type":"boolean"}},"additionalProperties":false}`)
	}
	write(t, filepath.Join(status, "main.star"), constant)
	write(t, filepath.Join(status, "manifest.json"), `{
        "schemaVersion":2,"version":1,"title":"Constant","entrypoint":"main.star","taskDocument":"TASK.md",
        "inputSchema":"in.json","outputSchema":"out.json","files":["main.star","TASK.md","in.json","out.json"],
        "permissions":{},"limits":{"wallTimeMs":3000,"maxSteps":2000,"maxResultBytes":1024,"maxLogBytes":1024}
    }`)
	write(t, filepath.Join(wait, "main.star"), `def main(ctx):
    stream.emit(type="action.ready", payload={})
    task.sleep(milliseconds=250)
    return {"ok": True}
`)
	write(t, filepath.Join(wait, "event.json"), `{"type":"object"}`)
	write(t, filepath.Join(wait, "manifest.json"), `{
        "schemaVersion":1,"version":1,"title":"Wait","entrypoint":"main.star","taskDocument":"TASK.md",
        "inputSchema":"in.json","outputSchema":"out.json","eventSchema":"event.json",
        "files":["main.star","TASK.md","in.json","out.json","event.json"],
        "limits":{"maxSteps":10000,"maxOutputBytes":4096,"maxEventBytes":4096,"maxSleepMs":3000}
    }`)
	return filepath.Join(root, "rule.json"), filepath.Join(status, "main.star")
}
