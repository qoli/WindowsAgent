package actionrun

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/actionsequence"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
)

// The mock key adapter records every attempt. Replacing the Rule after the
// review must not start a lifecycle, open a source or call that adapter.
func TestExpectedRuleCheckedBeforeEffects(t *testing.T) {
	ctx := context.Background()
	executor := &fakeExecutor{output: json.RawMessage(`{"ok":true}`)}
	m, store := newTestManager(t, executor)
	m.reactions = reactionTestSource{err: errors.New("must not open")}
	const id = "Game.exe"
	snap, err := m.rules.Pin(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	reviewed := rules.Identity{ID: id, Generation: snap.Version().Generation}
	if err = snap.Close(); err != nil {
		t.Fatal(err)
	}
	// Guidance can change without invalidating the selection.
	if err = os.WriteFile(filepath.Join(m.rules.Root(), id, "AGENTS.md"), []byte("new guide"), 0600); err != nil {
		t.Fatal(err)
	}
	finite := scriptlaunch.Invocation{Capability: "game/finite", Inputs: map[string]any{}, ExpectedRule: &reviewed}
	ok, err := m.Invoke(ctx, finite)
	if err != nil || ok.RuleVersion == nil || ok.RuleVersion.Generation != reviewed.Generation {
		t.Fatal(ok, err)
	}
	file := filepath.Join(m.rules.Root(), id, rules.RuleFilename)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte(strings.Replace(string(data), "Fixture.", "Changed.", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(err error) {
		t.Helper()
		var conflict *rules.GenerationConflict
		if !errors.As(err, &conflict) || conflict.Expected != reviewed || conflict.Actual.ID != id || conflict.Actual.Generation == reviewed.Generation {
			t.Fatal("missing expected and actual versions", err)
		}
	}
	_, err = m.Invoke(ctx, finite)
	check(err)
	_, err = m.Invoke(ctx, scriptlaunch.Invocation{Capability: "game/linear", Inputs: map[string]any{"mode": "WITHDRAW"}, ExpectedRule: &reviewed})
	check(err)
	_, err = m.InvokeSequence(ctx, actionsequence.Request{RuleID: id, ExpectedRule: &reviewed, Steps: []actionsequence.Step{{Action: "game/finite", Inputs: map[string]any{}}}})
	check(err)
	reaction := testReactionRequest()
	reaction.ExpectedRule = &reviewed
	_, err = m.RegisterReaction(ctx, reaction)
	check(err)
	events, err := store.ReadAfter(ctx, 0, 5)
	if calls := executor.callSnapshot(); err != nil || len(events) != 0 || len(m.Active(id)) != 0 || len(calls) != 1 || calls[0] != "game/finite" {
		t.Fatal("unexpected side effect", calls, events, err)
	}
}
