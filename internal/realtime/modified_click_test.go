package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

func modifiedConfig() Config {
	c := fixtureConfig()
	c.Scope.Operations = []Operation{ModClick}
	c.Scope.ModifiedClicks = []windowsinput.ClickChord{
		{Button: "LEFT", Keys: []string{"Key_LeftWin"}},
		{Button: "LEFT", Keys: []string{"Key_LeftShift"}},
		{Button: "RIGHT", Keys: []string{"Key_LeftWin", "Key_LeftShift"}},
	}
	return c
}

func TestModifiedClickGrantAndChoice(t *testing.T) {
	c := modifiedConfig()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	s := fixedScope(c.Scope)
	c.Scope.ModifiedClicks[0].Keys[0] = "Key_LeftControl"
	c.Scope.ModifiedClicks[1].Button = "RIGHT"
	if !reflect.DeepEqual(s, modifiedConfig().Scope) {
		t.Fatal("mutable grants")
	}
	for _, bad := range []string{
		"MODCLICK item", "MODCLICK LEFT item", "MODCLICK CTRL LEFT item", "MODCLICK LEFT CTRL item", "MODCLICK LEFT Key_LeftControl",
		"MODCLICK  LEFT Key_LeftShift item", "MODCLICK RIGHT Key_LeftAlt+Key_LeftAlt item", "MODCLICK LEFT Key_A item",
		"MODCLICK RIGHT Key_LeftControl Key_LeftShift item", "MODCLICK LEFT Key_LeftAlt+ item",
		"MODCLICK LEFT Key_LeftControl + Key_LeftShift item", "MODCLICK LEFT Key_LeftControl +Key_LeftShift item",
		"MODCLICK LEFT Key_LeftShift item|RIGHT", "MODCLICK LEFT Key_LeftControl item\nCLICK x",
	} {
		if _, err := parseDecision(bad); err != ErrOutput {
			t.Errorf("accepted %q", bad)
		}
	}
	for i, mutate := range []func(*Scope){
		func(s *Scope) { s.Operations = []Operation{Click} },
		func(s *Scope) { s.Operations = append(s.Operations, Press) },
		func(s *Scope) { s.Region = nil; s.Motion = nil },
		func(s *Scope) { s.ModifiedClicks = nil },
		func(s *Scope) { s.ModifiedClicks[0].Keys[0] = "Key_9" },
		func(s *Scope) { s.ModifiedClicks[1] = s.ModifiedClicks[0] },
		func(s *Scope) { s.ModifiedClicks[2].Keys = nil },
		func(s *Scope) { s.ModifiedClicks[2].Keys[1] = "Key_LeftWin" },
	} {
		c := modifiedConfig()
		mutate(&c.Scope)
		if c.Validate() != ErrScope {
			t.Errorf("invalid scope %d", i)
		}
	}
	d, err := parseDecision("MODCLICK RIGHT Key_LeftWin+Key_LeftShift a blue item")
	if err != nil || d.Target != "a blue item" || d.ModifierKeys != "Key_LeftWin Key_LeftShift" || !d.Op.Pointer() || d.Op.Keyboard() {
		t.Fatalf("parse %+v %v", d, err)
	}
	if !s.permitPointer(d, Point{200, 100}, 1000, 500) || s.permitPointer(d, Point{800, 300}, 1000, 500) {
		t.Fatal("modified click ignored grant or rectangle")
	}
	d.ModifierKeys = "Key_LeftShift Key_LeftWin"
	if s.permitPointer(d, Point{200, 100}, 1000, 500) {
		t.Fatal("permit changed key order")
	}
	for _, key := range []KeySequence{"Key_LeftControl", "Key_RightWin"} {
		other := Decision{Op: ModClick, ModifiedInput: ModifiedInput{Button: "LEFT", ModifierKeys: key}}
		if s.permitPointer(other, Point{200, 100}, 1000, 500) {
			t.Fatalf("substituted %s for Key_LeftWin", key)
		}
	}
	c = keysConfig()
	c.Scope.Operations = append(c.Scope.Operations, Click, Right)
	c.Scope.FullScreen = true
	c.Scope.Keyboard.Keys = append(c.Scope.Keyboard.Keys, "Key_LeftShift", "Key_LeftWin")
	if c.Validate() != nil || c.Scope.permitPointer(d, Point{88, 55}, 1000, 500) {
		t.Fatal("combined other grants")
	}
	if s.permitPointer(Decision{Op: Click}, Point{200, 100}, 1000, 500) || s.permitKeyboard(Decision{Op: Press, KeyInput: KeyInput{Keys: "Key_LeftWin", HoldMS: tapMS}}) {
		t.Fatal("implicit grant from MODCLICK")
	}
}

func TestModifiedClickSessionPreservesLiteralKeys(t *testing.T) {
	ctx := context.Background()
	s, f := fixtureSession(t, "READY", "MODCLICK RIGHT Key_LeftWin+Key_LeftShift a blue item", "500,500", "DONE", "DONE")
	s.scope = modifiedConfig().Scope
	tr, err := s.Next(ctx, allowBoundary)
	if err != nil || len(tr.Branches) != 3 || tr.Branches[2].Stage != Locate || f.prompts[2] != locatePrompt("a blue item") || !strings.Contains(f.prompts[1], "MODCLICK RIGHT Key_LeftWin+Key_LeftShift") || strings.Contains(f.prompts[1], "Key_LeftControl") {
		t.Fatalf("turn %+v err %v", tr, err)
	}
	original := tr.ModifiedInput
	tr.ModifierKeys = "Key_LeftAlt"
	call, err := s.Send(ctx, tr.ID, f.sample(tr.Frame.Sequence), successful, recorded)
	if err != nil || call.ModifiedInput != original || call.Point != tr.Point {
		t.Fatalf("changed call %+v %v", call, err)
	}
	receipt, err := s.Receive()
	if err != nil || receipt.Call != call || f.barriers != 1 {
		t.Fatal("incorrect receipt", err)
	}
	b, err := json.Marshal(receipt)
	var decoded Receipt
	if err != nil || json.Unmarshal(b, &decoded) != nil || decoded != receipt {
		t.Fatalf("receipt did not round trip %s", b)
	}
	done, err := s.Next(ctx, allowBoundary)
	if err != nil || done.Op != Done || !strings.Contains(f.prompts[4], `"modifierKeys":["Key_LeftWin","Key_LeftShift"]`) || strings.Contains(f.prompts[4], "Key_LeftControl") {
		t.Fatal("missing history", err)
	}
	if _, err = s.Verify(ctx, done.ID); err != nil {
		t.Fatal(err)
	}
}

func TestModifiedClicksAndIndependentActionsInOneEpisode(t *testing.T) {
	e, frames, host := episodeFixture(t,
		"item", "MODCLICK LEFT Key_LeftWin on the blue READY button", "250,500",
		"next item", "MODCLICK RIGHT Key_LeftWin+Key_LeftShift on the blue READY button", "750,500",
		"editor", "CLICK + button", "500,500",
		"focused", "PRESS Key_9",
		"finished", "DONE",
	)
	c := modifiedConfig()
	c.Scope.Operations = append(c.Scope.Operations, Click, Press)
	c.Scope.Keyboard = &KeyboardScope{Keys: []string{"Key_9"}}
	c.Limits.Actions = 4
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	e.config = c
	if err := e.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.result.End != "model_done" || e.result.Decisions != 5 || e.result.Receipts != 4 ||
		host.calls != 4 || frames.barriers != 4 || e.result.Vetoes != 0 {
		t.Fatalf("mixed episode lost an input or guard: %+v", e.result)
	}
}

func TestModifiedClickBudgetAndDrift(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		answers                 []string
		want                    error
		calls, vetoes, discards int
	}{
		{"one", []string{"READY", "MODCLICK LEFT Key_LeftWin item", "500,500", "SELECTED", "DONE"}, nil, 1, 0, 0},
		{"other-combination", []string{"a", "MODCLICK LEFT Key_LeftWin item", "500,500", "b", "MODCLICK LEFT Key_LeftShift item", "500,500", "c", "HANDOFF"}, nil, 2, 0, 0},
		{"repeat-even-after-wait", []string{"a", "MODCLICK LEFT Key_LeftWin item", "500,500", "a", "WAIT", "b", "MODCLICK LEFT Key_LeftWin item", "500,500", "c", "HANDOFF"}, nil, 2, 0, 0},
		{"ungranted", []string{"a", "MODCLICK LEFT Key_LeftWin+Key_LeftShift item", "500,500", "b", "MODCLICK RIGHT Key_LeftShift+Key_LeftWin item", "500,500", "c", "HANDOFF"}, nil, 0, 2, 0},
		{"plain-and-region", []string{"a", "CLICK item", "500,500", "b", "MODCLICK LEFT Key_LeftWin item", "0,0", "c", "HANDOFF"}, nil, 0, 2, 0},
		{"animation", []string{"a", "MODCLICK LEFT Key_LeftWin item", "500,500", "b", "HANDOFF"}, nil, 1, 0, 0},
		{"last", []string{"a", "MODCLICK LEFT Key_LeftWin item", "500,500"}, nil, 1, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, m, h := episodeFixture(t, tc.answers...)
			e.config = modifiedConfig()
			if tc.name == "animation" {
				m.guardChange = true
			}
			if tc.name == "last" {
				e.config.Limits.Decisions = 1
			}
			err := e.run(context.Background())
			if !errors.Is(err, tc.want) || h.calls != tc.calls || e.result.Receipts != tc.calls || e.result.Vetoes != tc.vetoes || e.result.Discarded != tc.discards {
				t.Fatalf("unexpected outcome %+v %v", e.result, err)
			}
		})
	}
}
