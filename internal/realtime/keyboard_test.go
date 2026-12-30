package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func keysConfig() Config {
	c := fixtureConfig()
	c.Scope = Scope{
		Foregrounds: c.Scope.Foregrounds,
		Operations:  []Operation{Press, Chord, Hold, Text},
		Keyboard: &KeyboardScope{
			Keys:         []string{"Key_9", "Key_7", "Key_Backspace"},
			Chords:       [][]string{{"Key_LeftControl", "Key_A"}},
			Holds:        []HoldGrant{{[]string{"Key_W"}, 500}, {[]string{"Key_LeftShift", "Key_W"}, 800}},
			MaxTextChars: 5,
		},
	}
	return c
}

func TestKeyboardGrammar(t *testing.T) {
	for _, tc := range []struct {
		line string
		op   Operation
		args KeyInput
	}{
		{"PRESS Key_I", Press, KeyInput{Keys: "Key_I", HoldMS: 60}},
		{"CHORD Key_LeftControl Key_A", Chord, KeyInput{Keys: "Key_LeftControl Key_A", HoldMS: 60}},
		{"HOLD 1 Key_W", Hold, KeyInput{Keys: "Key_W", HoldMS: 1}},
		{"HOLD 30000 Key_LeftShift Key_W", Hold, KeyInput{Keys: "Key_LeftShift Key_W", HoldMS: 30000}},
		{`TEXT " 你\"好 "`, Text, KeyInput{Text: ` 你"好 `, Characters: 5}},
		{`TEXT "\ud83d\ude00\\uD800"`, Text, KeyInput{Text: `😀\uD800`, Characters: 7}},
		{`TEXT "` + strings.Repeat("a", 256) + `"`, Text, KeyInput{Text: strings.Repeat("a", 256), Characters: 256}},
	} {
		got, err := parseDecision(tc.line)
		if err != nil || got.Op != tc.op || got.KeyInput != tc.args || got.Target != "" || !got.Op.Keyboard() || got.Op.Pointer() {
			t.Errorf("%q returned %+v, %v", tc.line, got, err)
		}
	}
	for _, bad := range []string{
		"PRESS A", "PRESS key_i", "PRESS  Key_I", "PRESS Key_I Key_A", "PRESS Key_F01", "PRESS Key_I\nWAIT", "PRESS Key_I|DONE",
		"CHORD Key_A", "CHORD Key_Enter Key_NumpadEnter", "CHORD Key_A Key_A", "CHORD Key_A Key_B Key_C Key_D Key_E Key_F Key_G Key_H Key_I",
		"HOLD Key_W", "HOLD +5 Key_W", "HOLD 005 Key_W", "HOLD 1.1 Key_W", "HOLD 0 Key_W", "HOLD 30001 Key_W", "HOLD 4294967297 Key_W", "HOLD 20 Key_X Key_Unknown",
		"KEYDOWN Key_A", "KEYUP Key_A", "TYPE abc", "TEXT abc", `TEXT ""`, `TEXT null`, `TEXT "\t"`, `TEXT "hi\n"`,
		`TEXT "\u2028"`, `TEXT "\u0000"`, `TEXT "\ud800"`, `TEXT "\udc00"`, `TEXT "\ud800z\udc00"`, `TEXT "x" "y"`,
		`TEXT "x" DONE`, `TEXT "` + strings.Repeat("a", 257) + `"`, "TEXT \"\xff\"",
	} {
		if _, err := parseDecision(bad); err != ErrOutput {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestKeyboardTraceCanBeReadAsTypedTurns(t *testing.T) {
	for _, line := range []string{"PRESS Key_9", "CHORD Key_LeftShift Key_A", "HOLD 800 Key_LeftShift Key_W", `TEXT "Hi世界"`} {
		d, err := parseDecision(line)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(Turn{Proposal: Proposal{ID: "trace", Decision: d}})
		if err != nil {
			t.Fatal(err)
		}
		var turn Turn
		d.Text = ""
		if err := json.Unmarshal(raw, &turn); err != nil || turn.Decision != d || turn.ID != "trace" {
			t.Fatalf("read trace %s: %v", raw, err)
		}
	}
	for _, raw := range []string{`["Key_A Key_B"]`, `["Key_Left","Key_LeftArrow"]`, `[]`, `null`, `"Key_A"`} {
		var seq KeySequence
		if json.Unmarshal([]byte(raw), &seq) == nil {
			t.Errorf("unexpected key array %s", raw)
		}
	}
}

func TestKeyboardDoesNotFollowAReboundForeground(t *testing.T) {
	ctx := context.Background()
	s, stream := fixtureSession(t, "field", "HOLD 500 Key_W", "other", "HANDOFF")
	s.scope = keysConfig().Scope
	turn, err := s.Next(ctx, allowBoundary)
	if err != nil {
		t.Fatal(err)
	}
	guard := stream.sample(turn.Frame.Sequence)
	close(stream.invalid)
	if _, err := s.Send(ctx, turn.ID, guard, successful, recorded); err != ErrSuperseded {
		t.Fatalf("accepted stale hold: %v", err)
	}
	if err := s.Discard(turn.ID); err != nil {
		t.Fatal(err)
	}
	stream.invalid = make(chan struct{})
	stream.epoch += 2
	next, err := s.Next(ctx, allowBoundary)
	if err != nil || next.Op != Handoff || next.Frame.Epoch != 3 || stream.barriers != 0 || len(s.history) != 0 ||
		strings.Contains(stream.prompts[3], `"reading":"field"`) || !strings.Contains(stream.prompts[3], s.task.Goal) {
		t.Fatal("stale command followed the old foreground or task was lost", err)
	}
}

func TestIndependentKeyboardGrants(t *testing.T) {
	c := keysConfig()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	s := fixedScope(c.Scope)
	c.Scope.Keyboard.Keys[0] = "Key_0"
	c.Scope.Keyboard.Chords[0][1] = "Key_W"
	c.Scope.Keyboard.Holds[0].Keys[0] = "Key_X"
	c.Scope.Keyboard.Holds[1].MaxMS++
	c.Scope.Keyboard.MaxTextChars++
	if !reflect.DeepEqual(s, keysConfig().Scope) {
		t.Fatal("mutating the caller's document changed the fixed scope")
	}
	for _, line := range []string{"PRESS Key_9", "CHORD Key_LeftControl Key_A", "HOLD 500 Key_W", "HOLD 800 Key_LeftShift Key_W", `TEXT "一二三四😀"`} {
		d, err := parseDecision(line)
		if err != nil || !s.permitKeyboard(d) {
			t.Errorf("missing grant for %s", line)
		}
	}
	for _, line := range []string{"PRESS Key_0", "PRESS Key_A", "PRESS Key_W", "CHORD Key_9 Key_7", "CHORD Key_A Key_LeftControl", "HOLD 501 Key_W", "HOLD 801 Key_LeftShift Key_W", "HOLD 1 Key_9", "HOLD 1 Key_W Key_LeftShift", `TEXT "123456"`} {
		d, err := parseDecision(line)
		if err != nil || s.permitKeyboard(d) {
			t.Errorf("expected valid but ungranted command %s", line)
		}
	}
	c = keysConfig()
	c.Scope.Operations = append(c.Scope.Operations, Click)
	c.Scope.Region = &Rect{10, 10, 50, 50}
	if c.Validate() != nil || c.Scope.permit(Click, Point{}, 100, 100) {
		t.Fatal("mixed scope broke pointer region")
	}
	for i, mutate := range []func(*Scope){
		func(s *Scope) { s.Keyboard = nil }, func(s *Scope) { s.FullScreen = true },
		func(s *Scope) { s.Operations = s.Operations[1:] }, func(s *Scope) { s.Keyboard.Keys = nil },
		func(s *Scope) { s.Keyboard.Chords = nil }, func(s *Scope) { s.Keyboard.Holds = nil },
		func(s *Scope) { s.Keyboard.Keys[0] = "Key_A Key_B" }, func(s *Scope) { s.Keyboard.Keys[0] = "Key_7" },
		func(s *Scope) { s.Keyboard.Chords[0] = []string{"Key_A"} },
		func(s *Scope) { s.Keyboard.Chords[0] = []string{"Key_Win", "Key_RightWin"} },
		func(s *Scope) { s.Keyboard.Chords = append(s.Keyboard.Chords, s.Keyboard.Chords[0]) },
		func(s *Scope) { s.Keyboard.Holds[0].MaxMS = 0 }, func(s *Scope) { s.Keyboard.Holds[0].MaxMS = 30001 },
		func(s *Scope) { s.Keyboard.Holds[0].Keys = s.Keyboard.Holds[1].Keys },
		func(s *Scope) { s.Keyboard.MaxTextChars = 257 }, func(s *Scope) { s.Keyboard.MaxTextChars = 0 },
	} {
		c := keysConfig()
		mutate(&c.Scope)
		if c.Validate() != ErrScope {
			t.Errorf("accepted ambiguous grant %d", i)
		}
	}
}

func TestKeyboardOneTurnAndRedactedHistory(t *testing.T) {
	ctx := context.Background()
	s, m := fixtureSession(t, "empty", `TEXT "hi界"`, "empty", "PRESS Key_Backspace", "done", "DONE")
	s.scope = keysConfig().Scope
	turn, err := s.Next(ctx, allowBoundary)
	if err != nil || len(turn.Branches) != 2 || turn.Text != "hi界" || len(m.prompts) != 2 || strings.Contains(m.prompts[1], "CLICK") || !strings.Contains(m.prompts[1], "CHORD Key_LeftControl Key_A") {
		t.Fatal("not a scoped two-branch decision", err)
	}
	turn.Text = "other"
	call, err := s.Send(ctx, turn.ID, m.sample(turn.Frame.Sequence), successful, recorded)
	if err != nil || call.Text != "hi界" {
		t.Fatal("mutable payload", err)
	}
	receipt, err := s.Receive()
	if err != nil || receipt.Call != call || m.barriers != 1 {
		t.Fatal(err)
	}
	b, err := json.Marshal([]any{turn, receipt, s.history})
	if err != nil || strings.Contains(string(b), "hi界") || strings.Contains(string(b), "other") || strings.Contains(string(b), `"point"`) || !strings.Contains(string(b), `"characters":3`) {
		t.Fatalf("unsafe or missing trace %s, %v", b, err)
	}
	next, err := s.Next(ctx, allowBoundary)
	if err != nil || next.Op != Press || !strings.Contains(m.prompts[3], "TEXT (3 characters)") || strings.Contains(m.prompts[3], "hi界") || len(next.Branches) != 2 {
		t.Fatal("wrong history", err)
	}
	if err = s.Veto(next.ID); err != nil {
		t.Fatal(err)
	}
	done, err := s.Next(ctx, allowBoundary)
	if err != nil || done.Op != Done || !strings.Contains(m.prompts[5], `"keys":["Key_Backspace"]`) || !strings.Contains(m.prompts[5], vetoed) || m.barriers != 2 {
		t.Fatal("missing veto", err)
	}
}

func TestKeyboardProtocolDeniesUnboundOrChangedCall(t *testing.T) {
	ctx := context.Background()
	s, _ := fixtureSession(t, "ready", "PRESS Key_A")
	if _, err := s.Next(ctx, allowBoundary); err != ErrOutput {
		t.Fatal("legacy session gained keyboard", err)
	}
	s, m := fixtureSession(t, "ready", "PRESS Key_A")
	s.scope = keysConfig().Scope
	p, err := s.Next(ctx, allowBoundary)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Send(ctx, p.ID, m.sample(p.Frame.Sequence), successful, recorded); err != ErrVeto {
		t.Fatal("ungranted input", err)
	}
	for _, line := range []string{"PRESS Key_9", "HOLD 500 Key_W", `TEXT "one"`} {
		s, m = fixtureSession(t, "ready", line)
		s.scope = keysConfig().Scope
		p, err = s.Next(ctx, allowBoundary)
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.Send(ctx, p.ID, m.sample(p.Frame.Sequence), func(ctx context.Context, c Call, accept func(Submission) error) (Receipt, error) {
			r, err := successful(ctx, c, accept)
			switch c.Op {
			case Text:
				r.Call.Text = "two"
			case Hold:
				r.Call.HoldMS++
			case Press:
				r.Call.Keys = "Key_7"
			}
			return r, err
		}, recorded)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.Receive(); !errors.Is(err, ErrReceipt) || !errors.Is(err, ErrUncertain) || m.barriers != 0 {
			t.Fatalf("changed %s receipt counted as success: %v", p.Op, err)
		}
	}
}
