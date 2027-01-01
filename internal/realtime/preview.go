package realtime

import "strings"

// DecisionPreview is an offline first turn. Its options are never read by Run.
type DecisionPreview struct {
	DebugDone bool
	Stage     Stage
	Reading   string
	Target    string
}

func (p DecisionPreview) Prompt(task Task) (string, error) {
	if p.Stage == Locate {
		target := strings.TrimSpace(p.Target)
		if target == "" || strings.ContainsAny(target, "\r\n\x00|") || coordinateTarget.MatchString(target) {
			return "", ErrPoint
		}
		if err := validateText(task.LocatePrompt); err != nil {
			return "", err
		}
		return task.locatePrompt(target), nil
	}
	if err := task.validate(); err != nil {
		return "", err
	}
	switch p.Stage {
	case Stability:
		return task.stabilityPrompt(), nil
	case Observe:
		return task.observePrompt(), nil
	case "", Decide:
		s := Session{task: task, scope: DesktopScope()}
		return s.renderDecisionPrompt(strings.TrimSpace(p.Reading), p.DebugDone)
	default:
		return "", ErrTask
	}
}

// Parse checks command syntax only. A model's reason is not independent proof.
func (p DecisionPreview) Parse(text string) (Decision, error) {
	return parseCommand(text, false, p.DebugDone)
}
