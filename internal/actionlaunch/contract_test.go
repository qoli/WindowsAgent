package actionlaunch

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/qoli/WindowsAgent/internal/actionsequence"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/rules"
)

func TestContractLoadsAndValidatesStreamingInputWithoutExecuting(t *testing.T) {
	rulesRoot := t.TempDir()
	ruleRoot := filepath.Join(rulesRoot, "game.exe")
	workflowRoot := filepath.Join(ruleRoot, "Actions", "workflow")
	if err := os.MkdirAll(workflowRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(ruleRoot, rules.RuleFilename), `{
  "schemaVersion":6,
  "description":"Streaming fixture.",
  "runtimeProfiles":{},
  "actions":{
    "game/workflow":{"path":"Actions/workflow","runtime":"windows-streaming-action-v1","execution":{"completion":"stream","lifecycle":"linear","interruptible":true},"registrableAs":[]}
  },
  "ephemeralActionSequence":{"allowedActions":["game/workflow"]},
  "registrations":{}
}`)
	writeTestFile(t, filepath.Join(ruleRoot, rules.AgentsFilename), "# Fixture\n")
	writeStreamingPackage(t, workflowRoot)
	ruleStore, err := rules.New(rulesRoot)
	if err != nil {
		t.Fatal(err)
	}
	executor, err := New(
		ruleStore, fakeObservationExecutor{}, fakeRegionCapturer{}, &fakeOCRRecognizer{}, fakeInputExecutor{}, fakePointerExecutor{},
		func() (foreground.Info, error) { return foreground.Info{ExecutableName: "game.exe"}, nil },
	)
	if err != nil {
		t.Fatal(err)
	}
	contract, err := executor.Contract("game/workflow")
	if err != nil {
		t.Fatal(err)
	}
	if contract.Action.ID != "game/workflow" || contract.Title != "Fixture" || len(contract.InputSchema) == 0 {
		t.Fatalf("contract = %+v", contract)
	}
	if err := contract.ValidateInput(map[string]any{"enabled": true}); err != nil {
		t.Fatal(err)
	}
	if err := contract.ValidateInput(map[string]any{}); err == nil {
		t.Fatal("invalid input was accepted")
	}
}

func TestRepositoryEphemeralSequenceContractsBuildOneStrictToolSchema(t *testing.T) {
	rulesRoot, err := filepath.Abs(filepath.Join("..", "..", "Rules"))
	if err != nil {
		t.Fatal(err)
	}
	ruleStore, err := rules.New(rulesRoot)
	if err != nil {
		t.Fatal(err)
	}
	executor, err := New(
		ruleStore, fakeObservationExecutor{}, fakeRegionCapturer{}, &fakeOCRRecognizer{}, fakeInputExecutor{}, fakePointerExecutor{},
		func() (foreground.Info, error) { return foreground.Info{ExecutableName: "EliteDangerous64.exe"}, nil },
	)
	if err != nil {
		t.Fatal(err)
	}
	actions, _, err := ruleStore.ReadActions("EliteDangerous64.exe")
	if err != nil {
		t.Fatal(err)
	}
	var candidates []actionsequence.Candidate
	for _, action := range actions {
		if !action.SequenceEligible {
			continue
		}
		contract, err := executor.Contract(action.ID)
		if err != nil {
			t.Fatalf("contract %s: %v", action.ID, err)
		}
		candidates = append(candidates, actionsequence.Candidate{
			ID: action.ID, Description: contract.Title, InputSchema: contract.InputSchema,
		})
	}
	if len(candidates) == 0 {
		t.Fatal("repository Rule exposes no ephemeral Action Sequence candidates")
	}
	schema, err := actionsequence.BuildToolSchema("EliteDangerous64.exe", candidates)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(schema)
	if err != nil || !json.Valid(encoded) || schema.Name != "run_action_sequence" || !schema.Strict {
		t.Fatalf("schema = %+v, err = %v", schema, err)
	}
}

func TestRepositoryRuntimeContractsMatchInspection(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := rules.New(root)
	if err != nil {
		t.Fatal(err)
	}
	ruleIDs, err := store.RuleIDs()
	if err != nil {
		t.Fatal(err)
	}
	e := &Executor{rules: store}
	seen := map[string]bool{}
	for _, rule := range ruleIDs {
		actions, _, err := store.ReadAllActions(rule)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range actions {
			seen[a.Runtime] = true
			info, err := Inspect(a)
			if err != nil {
				t.Fatal(err)
			}
			contract, err := e.Contract(a.ID)
			if a.Invocation.Mode == "external" {
				if !errors.Is(err, rules.ErrExternalRuntime) || a.SequenceEligible || a.Invocation.ActionAPI || a.Invocation.ScriptAPI {
					t.Errorf("%s exposed externally owned runtime, err=%v", a.ID, err)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s: %v", a.ID, err)
				continue
			}
			if contract.Title == "" || len(info.InputSchema) == 0 || len(info.OutputSchema) == 0 || !bytes.Equal(contract.InputSchema, info.InputSchema) || !bytes.Equal(contract.OutputSchema, info.OutputSchema) {
				t.Errorf("%s incomplete or inconsistent contract", a.ID)
			}
		}
	}
	if !seen[rules.ScreenParserRuntimeV1] || !seen[rules.ObservationRuntimeV1] || !seen[rules.PureDecisionRuntimeV1] {
		t.Fatal("expected external, hosted and internal fixtures")
	}
}

func TestCtrlClickMustBeInternalAtLoad(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/gem-quick-click")
	a := rules.Action{ID: "test/modified-click", Root: root, Runtime: rules.WindowsPointerActionRuntimeV1, Exposure: rules.ActionExposurePublic, Execution: rules.ActionExecution{Completion: "return"}}
	if _, err := Inspect(a); err == nil {
		t.Fatal("public modified click passed preflight")
	}
	a.Exposure = rules.ActionExposureInternal
	if _, err := Inspect(a); err != nil {
		t.Fatal(err)
	}
}
