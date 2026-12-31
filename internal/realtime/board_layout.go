package realtime

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

type Layout struct {
	Empty   string   `json:"empty"`
	Movable string   `json:"movable"`
	Goal    []string `json:"goal"`
}

type Choices struct {
	Label        string   `json:"label"`
	Sources      []string `json:"sources"`
	Destinations []string `json:"destinations"`
}

func (b BoardSpec) validLayout() bool {
	l := b.Layout
	if l == nil {
		return true
	}
	if len(l.Empty) != 1 || l.Movable == "" || len(l.Goal) != b.Rows {
		return false
	}
	for i, c := range l.Movable + l.Empty {
		if !strings.ContainsRune(b.Labels, c) || strings.ContainsRune(l.Movable[:i], c) {
			return false
		}
	}
	for _, row := range l.Goal {
		if len(row) != b.Columns || strings.Trim(row, b.Labels) != "" {
			return false
		}
	}
	return true
}

func (l Layout) options(state *BoardState) ([]Choices, error) {
	goal := strings.Join(l.Goal, "")
	now := strings.Join(state.Rows, "")
	if len(now) != len(goal) {
		return nil, ErrOutput
	}
	for label, n := range state.Counts {
		if strings.Count(goal, label) != n {
			return nil, ErrOutput
		}
	}
	byLabel := map[string]*Choices{}
	for _, v := range l.Movable {
		byLabel[string(v)] = &Choices{Label: string(v)}
	}
	cols := len(l.Goal[0])
	for i := range now {
		if now[i] == goal[i] {
			continue
		}
		current, want := string(now[i]), string(goal[i])
		if current != l.Empty && byLabel[current] == nil || want != l.Empty && byLabel[want] == nil {
			return nil, ErrOutput
		}
		addr := fmt.Sprintf("%d,%d", i/cols+1, i%cols+1)
		if current == l.Empty {
			byLabel[want].Destinations = append(byLabel[want].Destinations, addr)
		} else {
			byLabel[current].Sources = append(byLabel[current].Sources, addr)
		}
	}
	var choices []Choices
	for _, v := range l.Movable {
		group := byLabel[string(v)]
		if len(group.Sources) > 0 && len(group.Destinations) > 0 {
			choices = append(choices, *group)
		}
	}
	return choices, nil
}

func acceptsPair(options []Choices, d Decision) bool {
	for _, group := range options {
		if d.Op == Drag && strings.HasPrefix(d.Target, "CELL ") && strings.HasPrefix(d.Destination, "CELL ") && slices.Contains(group.Sources, d.Target[5:]) && slices.Contains(group.Destinations, d.Destination[5:]) {
			return true
		}
	}
	return false
}

func (s *Session) selectPair(t *Turn, ask questionFunc) (string, error) {
	l := s.task.Board.Layout
	options, err := l.options(t.Board)
	if err != nil {
		return "", err
	}
	t.Board.Choices = options
	data, _ := json.Marshal(options)
	rule := "No available pair. Reply HANDOFF."
	if slices.Equal(t.Board.Rows, l.Goal) {
		rule = "Grid matches. Reply DONE if the goal holds, otherwise HANDOFF."
	} else if len(options) > 0 && !s.observeOnly && slices.Contains(s.scope.Operations, Drag) {
		rule = fmt.Sprintf("Select ONE group and pick one source and one empty destination from that SAME group. Addresses are row,column. Reply exactly DRAG CELL r,c | CELL r,c replacing r,c with listed addresses. If unclear reply HANDOFF. Groups: %s", data)
	}
	prompt := s.task.Goal + "\n" + s.task.Guide + "\n" + t.Reading + "\n" + rule
	answer, err := ask(Decide, prompt, &t.Grid.Region)
	if err != nil {
		return "", err
	}
	d, err := parseDecision(answer)
	if err != nil {
		return "", err
	}
	if d.Op == Handoff || d.Op == Wait || d.Op == Done && slices.Equal(t.Board.Rows, l.Goal) || !s.observeOnly && slices.Contains(s.scope.Operations, Drag) && acceptsPair(options, d) {
		return answer, nil
	}
	return "", ErrOutput
}
