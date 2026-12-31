package realtime

import (
	"slices"
	"strings"

	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

// Bind the model's logical choice to one reviewed physical mapping. Strings
// keep the proposal, history, call and correlated receipt comparable by value.
type ModifiedInput struct {
	Button       string      `json:"button,omitempty"`
	Modifiers    string      `json:"modifiers,omitempty"`
	ModifierKeys KeySequence `json:"modifierKeys,omitempty"`
}

func parseModifiedClick(args string) (ModifiedInput, string, bool) {
	button, rest, ok := strings.Cut(args, " ")
	modifiers, target, hasTarget := strings.Cut(rest, " ")
	if !ok || !hasTarget || !windowsinput.ValidClickModifiers(button, modifiers) {
		return ModifiedInput{}, "", false
	}
	return ModifiedInput{Button: button, Modifiers: modifiers}, target, true
}

func (s Scope) validModifiedClicks() bool {
	if slices.Contains(s.Operations, ModClick) != (len(s.ModifiedClicks) > 0) || s.ModifiedClicks != nil && len(s.ModifiedClicks) == 0 {
		return false
	}
	for i, c := range s.ModifiedClicks {
		if !c.Valid() || slices.ContainsFunc(s.ModifiedClicks[:i], func(prev windowsinput.ClickChord) bool {
			return prev.Button == c.Button && prev.Modifiers == c.Modifiers
		}) {
			return false
		}
	}
	return true
}

func (s Scope) modifierKeys(button, modifiers string) KeySequence {
	for _, c := range s.ModifiedClicks {
		if c.Button == button && c.Modifiers == modifiers && c.Valid() {
			return KeySequence(strings.Join(c.Keys, " "))
		}
	}
	return ""
}

func (s Scope) permitPointer(d Decision, p Point, w, h int) bool {
	if d.KeyInput != (KeyInput{}) || !s.permit(d.Op, p, w, h) {
		return false
	}
	if d.Op != ModClick {
		return d.ModifiedInput == (ModifiedInput{})
	}
	return d.ModifierKeys != "" && d.ModifierKeys == s.modifierKeys(d.Button, d.Modifiers)
}

func (m ModifiedInput) chord() windowsinput.ClickChord {
	return windowsinput.ClickChord{Button: m.Button, Modifiers: m.Modifiers, Keys: m.ModifierKeys.names()}
}
