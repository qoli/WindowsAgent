package realtime

import (
	"slices"
	"strings"

	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

// The same physical names appear in the decision, grant, dispatch and
// receipt. Keep them immutable and comparable like other key sequences.
type ModifiedInput struct {
	ModifierKeys KeySequence `json:"modifierKeys,omitempty"`
}

func (op Operation) button() string {
	switch op {
	case Click:
		return "LEFT"
	case Right:
		return "RIGHT"
	}
	return ""
}

func parseClickModifiers(op Operation, args string) (ModifiedInput, string, bool) {
	names, target, hasTarget := strings.Cut(args, " ")
	m := ModifiedInput{ModifierKeys: KeySequence(strings.ReplaceAll(names, "+", " "))}
	// A space separates the target. Never downgrade a malformed multi-key
	// command by treating the second key as part of the target.
	target = strings.TrimSpace(target)
	next := strings.TrimSpace(strings.TrimPrefix(target, "+"))
	if !hasTarget || !m.chord(op).Valid() || target == "" || strings.HasPrefix(next, "Key_") {
		return ModifiedInput{}, "", false
	}
	return m, target, true
}

func (m ModifiedInput) chord(op Operation) windowsinput.ClickChord {
	return windowsinput.ClickChord{Button: op.button(), Keys: m.ModifierKeys.names()}
}

func hasClick(grants []windowsinput.ClickChord, c windowsinput.ClickChord) bool {
	return slices.ContainsFunc(grants, func(grant windowsinput.ClickChord) bool {
		return grant.Button == c.Button && slices.Equal(grant.Keys, c.Keys)
	})
}

func (s Scope) validModifiedClicks() bool {
	if s.ModifiedClicks != nil && len(s.ModifiedClicks) == 0 {
		return false
	}
	for i, c := range s.ModifiedClicks {
		if c.Keys == nil || len(c.Keys) > 0 && !c.Valid() || hasClick(s.ModifiedClicks[:i], c) ||
			!slices.ContainsFunc(s.Operations, func(op Operation) bool { return c.Button != "" && op.button() == c.Button }) {
			return false
		}
	}
	return true
}

func (s Scope) permitPointer(d Decision, p Point, w, h int) bool {
	if d.KeyInput != (KeyInput{}) || !s.permit(d.Op, p, w, h) {
		return false
	}
	if d.Op.button() == "" {
		return d.ModifierKeys == ""
	}
	chord := d.chord(d.Op)
	if d.ModifierKeys != "" && !chord.Valid() {
		return false
	}
	if s.Desktop {
		return true
	}
	if !s.limitsButton(d.Op) {
		return d.ModifierKeys == ""
	}
	return hasClick(s.ModifiedClicks, chord)
}

// An explicit list restricts only that button. An empty key sequence grants a plain click.
func (s Scope) limitsButton(op Operation) bool {
	return slices.ContainsFunc(s.ModifiedClicks, func(c windowsinput.ClickChord) bool { return c.Button == op.button() })
}
