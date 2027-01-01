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
	c.Scope.Operations = []Operation{Click, Right}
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
		"MODCLICK LEFT Key_LeftShift AT 500,500", "CLICK Key_LeftControl",
		"RIGHT Key_LeftAlt+Key_LeftAlt AT 0,0", "CLICK Key_A AT 1,1",
		"RIGHT Key_LeftControl Key_LeftShift AT 1,1", "CLICK Key_LeftAlt+ AT 1,1",
		"CLICK Key_LeftControl + Key_LeftShift AT 1,1", "CLICK Key_LeftControl +Key_LeftShift AT 1,1",
		"CLICK Key_LeftShift AT 1,1|RIGHT", "CLICK Key_LeftControl AT 1,1\nCLICK x",
	} {
		if _, err := parseDecision(bad); err != ErrOutput {
			t.Errorf("accepted %q", bad)
		}
	}
	for i, mutate := range []func(*Scope){
		func(s *Scope) { s.Operations = []Operation{Click} },
		func(s *Scope) { s.Operations = append(s.Operations, Press) },
		func(s *Scope) { s.Region = nil; s.Motion = nil },
		func(s *Scope) { s.ModifiedClicks = []windowsinput.ClickChord{} },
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
	d, err := parseDecision("RIGHT Key_LeftWin+Key_LeftShift label")
	if err != nil || d.Target != "label" || d.ModifierKeys != "Key_LeftWin Key_LeftShift" || !d.Op.Pointer() || d.Op.Keyboard() {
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
		other := Decision{Op: Click, ModifiedInput: ModifiedInput{ModifierKeys: key}}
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
		t.Fatal("implicit plain click or key grant")
	}
}

func TestModifiedClickSessionPreservesLiteralKeys(t *testing.T) {
	ctx := context.Background()
	f := &synthetic{epoch: 1, answers: []string{"READY", "ready", "RIGHT Key_LeftWin+Key_LeftShift label", "500,500", "READY", "result", "DONE"}}
	scope := modifiedConfig().Scope
	s, err := NewSessionWithScope(fixtureTask, f, scope)
	if err != nil {
		t.Fatal(err)
	}
	// This fixture replays the explicit VLM-only protocol.
	s.locators = []string{"locate-vlm"}
	scope.ModifiedClicks[2].Keys[0] = "Key_LeftControl"
	tr, err := s.Next(ctx, allowBoundary)
	if err != nil || len(tr.Branches) != 4 || f.prompts[3] != locatePrompt("label") || tr.Op != Right || strings.Contains(f.prompts[2], "MODCLICK") || !strings.Contains(f.prompts[2], "RIGHT Key_LeftWin+Key_LeftShift") || strings.Contains(f.prompts[2], "Key_LeftControl") {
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
	if err != nil || done.Op != Done || !strings.Contains(f.prompts[6], `"modifierKeys":["Key_LeftWin","Key_LeftShift"]`) || strings.Contains(f.prompts[6], "Key_LeftControl") {
		t.Fatal("missing history", err)
	}
	if err = s.Done(done.ID); err != nil {
		t.Fatal(err)
	}
}

func TestModifiedClicksAndIndependentActionsInOneEpisode(t *testing.T) {
	e, frames, host := liveEpisodeFixture(t,
		"READY", "ready", "CLICK Key_LeftWin label", "250,500",
		"READY", "ready", "RIGHT Key_LeftWin+Key_LeftShift label", "750,500",
		"READY", "ready", "CLICK label", "500,500",
		"READY", "label", "PRESS Key_9",
		"READY", "updated", "DONE",
	)
	c := modifiedConfig()
	c.Scope.Operations = append(c.Scope.Operations, Press)
	c.Scope.ModifiedClicks = append(c.Scope.ModifiedClicks, windowsinput.ClickChord{Button: "LEFT", Keys: []string{}})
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
		{"one", []string{"READY", "ready", "CLICK Key_LeftWin label", "500,500", "READY", "updated", "DONE"}, nil, 1, 0, 0},
		{"other-combination", []string{"READY", "ready", "CLICK Key_LeftWin label", "500,500", "READY", "ready", "CLICK Key_LeftShift label", "500,500", "READY", "updated", "HANDOFF"}, nil, 2, 0, 0},
		{"repeat-even-after-wait", []string{"READY", "ready", "CLICK Key_LeftWin label", "500,500", "READY", "pending", "WAIT", "READY", "ready", "CLICK Key_LeftWin label", "500,500", "READY", "updated", "HANDOFF"}, nil, 2, 0, 0},
		{"ungranted", []string{"READY", "ready", "CLICK Key_LeftWin+Key_LeftShift label", "500,500", "READY", "ready", "RIGHT Key_LeftShift+Key_LeftWin label", "500,500", "READY", "updated", "HANDOFF"}, nil, 0, 2, 0},
		{"plain-and-region", []string{"READY", "ready", "CLICK label", "500,500", "READY", "ready", "CLICK Key_LeftWin label", "0,0", "READY", "updated", "HANDOFF"}, nil, 0, 2, 0},
		{"animation", []string{"READY", "ready", "CLICK Key_LeftWin label", "500,500", "READY", "updated", "HANDOFF"}, nil, 1, 0, 0},
		{"last", []string{"READY", "ready", "CLICK Key_LeftWin label", "500,500"}, nil, 1, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, m, h := liveEpisodeFixture(t, tc.answers...)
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
