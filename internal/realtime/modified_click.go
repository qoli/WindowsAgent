package realtime

import (
	"slices"
	"strings"

	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

// The same physical names appear in the decision, grant, dispatch and
// receipt. Keep them immutable and comparable like other key sequences.
type ModifiedInput struct {
	Button       string      `json:"button,omitempty"`
	ModifierKeys KeySequence `json:"modifierKeys,omitempty"`
}

func parseModifiedClick(args string) (ModifiedInput, string, bool) {
	button, rest, ok := strings.Cut(args, " ")
	names, target, hasTarget := strings.Cut(rest, " ")
	m := ModifiedInput{Button: button, ModifierKeys: KeySequence(strings.ReplaceAll(names, "+", " "))}
	// A space separates the target. Never downgrade a malformed multi-key
	// command by treating the second key as part of the target.
	remainder := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(target), "+"))
	if !ok || !hasTarget || !m.chord().Valid() || strings.HasPrefix(remainder, "Key_") {
		return ModifiedInput{}, "", false
	}
	return m, target, true
}

func (m ModifiedInput) chord() windowsinput.ClickChord {
	return windowsinput.ClickChord{Button: m.Button, Keys: m.ModifierKeys.names()}
}

func hasClick(grants []windowsinput.ClickChord, c windowsinput.ClickChord) bool {
	return slices.ContainsFunc(grants, func(grant windowsinput.ClickChord) bool {
		return grant.Button == c.Button && slices.Equal(grant.Keys, c.Keys)
	})
}

func (s Scope) validModifiedClicks() bool {
	if slices.Contains(s.Operations, ModClick) != (len(s.ModifiedClicks) > 0) || s.ModifiedClicks != nil && len(s.ModifiedClicks) == 0 {
		return false
	}
	for i, c := range s.ModifiedClicks {
		if !c.Valid() || hasClick(s.ModifiedClicks[:i], c) {
			return false
		}
	}
	return true
}

func (s Scope) permitPointer(d Decision, p Point, w, h int) bool {
	if d.KeyInput != (KeyInput{}) || !s.permit(d.Op, p, w, h) {
		return false
	}
	if d.Op != ModClick {
		return d.ModifiedInput == (ModifiedInput{})
	}
	if s.Desktop {
		return d.chord().Valid()
	}
	return hasClick(s.ModifiedClicks, d.chord())
}
