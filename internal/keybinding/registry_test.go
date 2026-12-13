package keybinding

import (
	"context"
	"errors"
	"testing"
)

func TestRegistryValidatesOwnershipBeforeDispatch(t *testing.T) {
	calls := 0
	r := Resolver{ID: "fixture-v1", RuleID: "Game.exe", Resolve: func(ctx context.Context, controls []string) (Match, error) {
		calls++
		controls[0] = "changed"
		return Match{Keys: []string{"Key_Escape"}}, nil
	}}
	for _, invalid := range [][]Resolver{{r, r}, {{}}, {{ID: Literal, RuleID: r.RuleID, Resolve: r.Resolve}}, {{ID: r.ID, Resolve: r.Resolve}}, {{ID: r.ID, RuleID: r.RuleID}}} {
		if _, err := New(invalid...); err == nil {
			t.Fatalf("accepted invalid registry: %+v", invalid)
		}
	}
	registry, err := New(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Check(Literal, ""); err != nil {
		t.Fatal(err)
	}
	controls := []string{"Select"}
	for _, tc := range []struct{ id, rule string }{{"unknown-v1", r.RuleID}, {r.ID, "Other.exe"}, {Literal, r.RuleID}, {r.ID, ""}} {
		if _, err := registry.Resolve(context.Background(), tc.id, tc.rule, controls); err == nil {
			t.Fatalf("accepted %+v", tc)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := registry.Resolve(ctx, r.ID, r.RuleID, controls); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	if calls != 0 {
		t.Fatalf("ran resolver on rejected request: %d", calls)
	}
	m, err := registry.Resolve(context.Background(), r.ID, "GAME.exe", controls)
	if err != nil || m.Keys[0] != "Key_Escape" || calls != 1 || controls[0] != "Select" {
		t.Fatalf("result=%+v calls=%d err=%v", m, calls, err)
	}
}
