package realtime

import (
	"reflect"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
)

func TestLocalDeviceKeyboardCapabilities(t *testing.T) {
	info := DeviceInfo{Name: "test", Frames: "frames", Actions: "actions", Operations: []Operation{Move, Text, Press}, Keyboard: &KeyboardScope{Keys: []string{"Key_Enter"}, MaxTextChars: 64}}
	for _, tc := range []struct {
		name     string
		ops      []Operation
		keyboard *KeyboardScope
		ok       bool
	}{
		{"implicit", nil, nil, true},
		{"keyboard only", []Operation{Press}, &KeyboardScope{Keys: []string{"Key_Enter"}}, true},
		{"limited", []Operation{Text}, &KeyboardScope{MaxTextChars: 8}, true},
		{"too long", []Operation{Text}, &KeyboardScope{MaxTextChars: 65}, false},
		{"unknown key", []Operation{Press}, &KeyboardScope{Keys: []string{"Key_Tab"}}, false},
		{"unavailable", []Operation{Chord}, &KeyboardScope{Chords: [][]string{{"Key_LeftShift", "Key_A"}}}, false},
		{"missing", []Operation{Text}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := Connection{ReaderID: "reader", Info: info, Frames: &evidencereader.Reader{}, Input: &fixtureHost{}}
			cfg := fixtureConfig()
			want := Scope{Operations: tc.ops, Keyboard: tc.keyboard}
			cfg.Scope = want
			if tc.ops == nil {
				cfg.Scope = DesktopScope()
				want = Scope{FullScreen: true, Operations: info.Operations, Keyboard: info.Keyboard}
			}
			err := c.bind(&cfg)
			if (err == nil) != tc.ok || tc.ok && !reflect.DeepEqual(cfg.Scope, want) {
				t.Fatalf("got %+v, err %v", cfg.Scope, err)
			}
		})
	}
	for _, bad := range []*KeyboardScope{nil, {MaxTextChars: 257, Keys: []string{"Key_Tab"}}, {MaxTextChars: 1, Keys: []string{"unknown"}}} {
		cfg := fixtureConfig()
		cfg.Scope = DesktopScope()
		c := Connection{ReaderID: "reader", Info: info, Frames: &evidencereader.Reader{}, Input: &fixtureHost{}}
		c.Info.Keyboard = bad
		if c.bind(&cfg) == nil {
			t.Fatal("accepted invalid capabilities")
		}
	}
}

func TestKeyboardDecisionInstructionsFollowScope(t *testing.T) {
	s, _ := fixtureSession(t)
	s.task.ObservePrompt = "inspect"
	for _, op := range []Operation{Move, Press, Text} {
		s.scope = Scope{Operations: []Operation{op}}
		if op == Text {
			s.scope.Keyboard = &KeyboardScope{MaxTextChars: 64}
		}
		if op == Press {
			s.scope.Keyboard = &KeyboardScope{Keys: []string{"Key_Enter"}}
		}
		p, err := s.renderDecisionPrompt("test", false)
		if err != nil || strings.Contains(p, `"action":"text"`) != (op == Text) || strings.Contains(p, `"action":"press"`) != (op == Press) {
			t.Fatalf("wrong instructions for %v: %v %s", op, err, p)
		}
	}
}
