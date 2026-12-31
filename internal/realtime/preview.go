package realtime

// DecisionPreview is an offline first turn. Its options are never read by Run.
type DecisionPreview struct {
	DebugDone bool
}

func (p DecisionPreview) Prompt(task Task) (string, error) {
	if err := task.validate(); err != nil {
		return "", err
	}
	s := Session{task: task, scope: DesktopScope()}
	return s.renderDecisionPrompt("", p.DebugDone)
}

// Parse checks command syntax only. A model's reason is not independent proof.
func (p DecisionPreview) Parse(text string) (Decision, error) {
	return parseCommand(text, false, p.DebugDone)
}
