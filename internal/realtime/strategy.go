package realtime

import (
	"fmt"
	"strings"
)

// Per foreground epoch. Keep a bounded receipt window independent of prompt
// trimming. Coordinates stay local and never become proposed targets.
type strategyMemory struct {
	inputs    []attempt
	lastPivot uint64
	previous  string
}

type attempt struct {
	action, target string
	point          Point
	pointer        bool
}

func (m *strategyMemory) record(d Decision, p Point) {
	const window = 16
	if len(m.inputs) == window {
		m.inputs = m.inputs[1:]
	}
	m.inputs = append(m.inputs, attempt{d.summary(), strings.Join(strings.Fields(d.Target), " "), p, d.Op.Pointer()})
}

func (m *strategyMemory) pivot(turn uint64) {
	if len(m.inputs) > 0 {
		m.previous = m.summary()
	}
	m.lastPivot = turn
	m.inputs = nil
}

// Report counts relative to the latest delivery, even if readings differ.
// Similar clicks can be intentional. Only the model can assess progress.
func (m *strategyMemory) summary() string {
	if len(m.inputs) == 0 {
		return ""
	}
	last := m.inputs[len(m.inputs)-1]
	same, nearby := 0, 0
	for _, a := range m.inputs {
		if a.action != last.action {
			continue
		}
		if strings.EqualFold(a.target, last.target) {
			same++
		}
		dx, dy := a.point.X-last.point.X, a.point.Y-last.point.Y
		if last.pointer && dx >= -8 && dx <= 8 && dy >= -8 && dy <= 8 {
			nearby++
		}
	}
	msg := fmt.Sprintf("Last %d acknowledged inputs: %dx %s", len(m.inputs), same, last.action)
	if last.pointer {
		target := []rune(last.target)
		if len(target) > 96 {
			target = append(target[:96], '…')
		}
		msg += fmt.Sprintf(" target %q; %d same gesture within 8 px per axis of latest", string(target), nearby)
	}
	return msg
}

func (m *strategyMemory) prompt(turn uint64) string {
	const guidance = "\nFollow the guide. Judge progress yourself. Repetition alone proves nothing. " +
		"WAIT for pending effects. If stalled, you may choose PIVOT to reconsider on a fresh frame without input. " +
		"Keep the goal and restrictions. HANDOFF if blocked with no safe alternative."
	var b strings.Builder
	if m.lastPivot != 0 {
		fmt.Fprintf(&b, "\nPIVOT %d turn(s) ago. Do not replay uncertain inputs.", turn-m.lastPivot)
		if len(m.inputs) == 0 {
			b.WriteString(" Recheck assumptions and seek a different permitted route.")
		}
		if m.previous != "" {
			b.WriteString("\nBefore pivot (effects unverified): " + m.previous)
		}
	}
	if len(m.inputs) > 0 {
		b.WriteString("\nCurrent approach (effects unverified): " + m.summary())
	}
	return b.String() + guidance
}
