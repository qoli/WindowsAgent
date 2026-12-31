package realtime

import (
	"fmt"
	"strings"
)

// Per foreground epoch. Keep a bounded receipt window independent of prompt
// trimming. Coordinates stay local and never become proposed targets.
type strategyMemory struct{ inputs []attempt }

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

// Report counts relative to the latest delivery, even if readings differ.
// Similar clicks can be intentional. Only the model can assess progress.
func (m *strategyMemory) prompt() string {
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
	if same < 2 && nearby < 2 {
		return ""
	}
	msg := fmt.Sprintf("\nLast %d acknowledged inputs: ", len(m.inputs))
	if same > 1 {
		msg += fmt.Sprintf("%dx ", same)
	}
	msg += last.action
	if last.pointer {
		target := []rune(last.target)
		if len(target) > 96 {
			target = append(target[:96], '…')
		}
		msg += fmt.Sprintf(" target %q", string(target))
		if nearby > 1 {
			msg += fmt.Sprintf("; %d same gesture within 8 px per axis of latest", nearby)
		}
	}
	return msg
}
