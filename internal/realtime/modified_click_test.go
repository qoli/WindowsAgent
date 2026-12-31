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
		{Button: "LEFT", Modifiers: "CTRL", Keys: []string{"Key_LeftWin"}},
		{Button: "LEFT", Modifiers: "SHIFT", Keys: []string{"Key_LeftShift"}},
		{Button: "RIGHT", Modifiers: "CTRL+SHIFT", Keys: []string{"Key_LeftWin", "Key_LeftShift"}},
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
		t.Fatal("mutable mapping")
	}
	for _, bad := range []string{"MODCLICK item", "MODCLICK LEFT item", "MODCLICK CTRL LEFT item", "MODCLICK LEFT CTRL", "MODCLICK  LEFT CTRL item", "MODCLICK RIGHT CTRL+CTRL item", "MODCLICK LEFT Key_LeftControl item", "MODCLICK LEFT SHIFT item|RIGHT", "MODCLICK LEFT CTRL item\nCLICK x"} {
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
		func(s *Scope) { s.ModifiedClicks[1].Modifiers = "CTRL" },
		func(s *Scope) { s.ModifiedClicks[2].Keys = s.ModifiedClicks[2].Keys[:1] },
		func(s *Scope) { s.ModifiedClicks[2].Modifiers = "CTRL+CTRL" },
	} {
		c := modifiedConfig()
		mutate(&c.Scope)
		if c.Validate() != ErrScope {
			t.Errorf("invalid scope %d", i)
		}
	}
	d, err := parseDecision("MODCLICK RIGHT CTRL+SHIFT a blue item")
	if err != nil || d.Target != "a blue item" || d.ModifierKeys != "" || !d.Op.Pointer() || d.Op.Keyboard() {
		t.Fatalf("parse %+v %v", d, err)
	}
	d.ModifierKeys = s.modifierKeys(d.Button, d.Modifiers)
	if d.ModifierKeys != "Key_LeftWin Key_LeftShift" || !s.permitPointer(d, Point{200, 100}, 1000, 500) || s.permitPointer(d, Point{800, 300}, 1000, 500) {
		t.Fatal("modified click ignored mapping or rectangle")
	}
	d.ModifierKeys = "Key_LeftShift Key_LeftWin"
	if s.permitPointer(d, Point{200, 100}, 1000, 500) {
		t.Fatal("permit changed physical mapping")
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

func TestModifiedClickSessionOwnsBinding(t *testing.T) {
	ctx := context.Background()
	s, f := fixtureSession(t, "READY", "MODCLICK RIGHT CTRL+SHIFT a blue item", "500,500", "DONE", "DONE")
	s.scope = modifiedConfig().Scope
	tr, err := s.Next(ctx, allowBoundary)
	if err != nil || len(tr.Branches) != 3 || tr.Branches[2].Stage != Locate || f.prompts[2] != locatePrompt("a blue item") || !strings.Contains(f.prompts[1], "MODCLICK RIGHT CTRL+SHIFT") || strings.Contains(f.prompts[1], "Key_LeftWin") {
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
	if err != nil || done.Op != Done || !strings.Contains(f.prompts[4], `"modifiers":"CTRL+SHIFT"`) || strings.Contains(f.prompts[4], "Key_LeftWin") {
		t.Fatal("missing history", err)
	}
	if _, err = s.Verify(ctx, done.ID); err != nil {
		t.Fatal(err)
	}
}

func TestModifiedClickBudgetAndDrift(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		answers                 []string
		want                    error
		calls, vetoes, discards int
	}{
		{"one", []string{"READY", "MODCLICK LEFT CTRL item", "500,500", "SELECTED", "DONE"}, nil, 1, 0, 0},
		{"other-combination", []string{"a", "MODCLICK LEFT CTRL item", "500,500", "b", "MODCLICK LEFT SHIFT item", "500,500", "c", "HANDOFF"}, nil, 2, 0, 0},
		{"repeat-even-after-wait", []string{"a", "MODCLICK LEFT CTRL item", "500,500", "a", "WAIT", "b", "MODCLICK LEFT CTRL item", "500,500"}, ErrRepeat, 1, 0, 0},
		{"ungranted", []string{"a", "MODCLICK LEFT CTRL+SHIFT item", "500,500", "b", "MODCLICK RIGHT SHIFT+CTRL item", "500,500"}, ErrVeto, 0, 2, 0},
		{"plain-and-region", []string{"a", "CLICK item", "500,500", "b", "MODCLICK LEFT CTRL item", "0,0"}, ErrVeto, 0, 2, 0},
		{"stale", []string{"a", "MODCLICK LEFT CTRL item", "500,500", "b", "HANDOFF"}, nil, 0, 0, 1},
		{"last", []string{"a", "MODCLICK LEFT CTRL item"}, ErrBudget, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, m, h := episodeFixture(t, tc.answers...)
			e.config = modifiedConfig()
			if tc.name == "stale" {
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
