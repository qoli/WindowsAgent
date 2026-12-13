package rules

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestRuntimePolicyAndPublicLookup(t *testing.T) {
	root := t.TempDir()
	entries := map[string]ActionDeclaration{
		"test/external": {Path: "Actions/external", Runtime: ScreenParserRuntimeV1, Execution: returnExecution(), RegistrableAs: []string{}},
		"test/private":  {Path: "Actions/private", Runtime: ScreenParserRuntimeV1, Execution: returnExecution(), Exposure: ActionExposureInternal, RegistrableAs: []string{}},
		"test/invalid":  {Path: "Actions/invalid", Runtime: StreamingActionRuntimeV1, Execution: returnExecution(), RegistrableAs: []string{}},
		"test/status":   {Path: "Actions/status", Runtime: ObservationRuntimeV1, Execution: returnExecution(), RegistrableAs: []string{}},
	}
	writeRule(t, root, "Test.exe", "Test.", "# Test", entries, nil)
	for _, entry := range entries {
		if err := os.MkdirAll(filepath.Join(root, "Test.exe", entry.Path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	store, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]error{"test/private": fs.ErrNotExist, "test/invalid": ErrUnsupportedRuntime, "test/external": ErrExternalRuntime, "test/status": nil} {
		a, err := store.ResolvePublicAction(id)
		if !errors.Is(err, want) {
			t.Errorf("%s returned %v, want %v", id, err, want)
		}
		if want == nil && (!a.Invocation.ActionAPI || !a.Invocation.ScriptAPI || a.Invocation.Mode != "agent") {
			t.Errorf("%s routes=%+v", id, a.Invocation)
		}
	}
	scripts, _, err := store.ReadScripts("Test.exe")
	if err != nil || len(scripts) != 1 || scripts[0].ID != "test/status" {
		t.Fatalf("scripts=%+v err=%v", scripts, err)
	}
	a, err := store.ResolveAction("test/external")
	if err != nil {
		t.Fatal(err)
	}
	a.Invocation = InvocationSupport{Mode: "agent", ActionAPI: true}
	if !errors.Is(a.CheckRuntime(), ErrExternalRuntime) {
		t.Fatal("trusted forged catalog entry")
	}
}

func TestRuntimePolicyIsStaticAndCompletionSpecific(t *testing.T) {
	copy := ActionRuntimes()
	delete(copy, ObservationRuntimeV1)
	if _, ok := ActionRuntimes()[ObservationRuntimeV1]; !ok {
		t.Fatal("mutable runtime policy")
	}
	for id, spec := range ActionRuntimes() {
		a := Action{Runtime: id, Exposure: ActionExposurePublic, Execution: ActionExecution{Completion: spec.Completion}}
		if spec.InternalOnly {
			a.Exposure = ActionExposureInternal
		}
		support := a.support()
		if (spec.External || spec.InternalOnly) && (spec.Sequence || support.ActionAPI || support.ScriptAPI) {
			t.Errorf("exposed %s", id)
		}
		if (support.Mode == "external") != spec.External || (support.Mode == "internal") != spec.InternalOnly || support.ScriptAPI != (id == ObservationRuntimeV1) {
			t.Errorf("inconsistent policy for %s", id)
		}
		if spec.Completion == CompletionReturn {
			a.Execution.Completion = CompletionStream
		} else {
			a.Execution.Completion = CompletionReturn
		}
		if !errors.Is(a.CheckRuntime(), ErrUnsupportedRuntime) || a.support().Mode != "unsupported" {
			t.Errorf("%s accepted incompatible completion", id)
		}
	}
}
