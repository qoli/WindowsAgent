package realtime

import (
	"encoding/json"
	"strings"

	"github.com/qoli/WindowsAgent/internal/locator"
)

// DecisionPreview is an offline first turn. Its options are never read by Run.
type DecisionPreview struct {
	Locators  locator.Tools
	DebugDone bool
	Stage     Stage
	Reading   string
	Target    string
}

func (p DecisionPreview) mode() Mode {
	if p.Stage == Act {
		return Direct
	}
	return Staged
}

func (p DecisionPreview) Prompt(task Task) (string, error) {
	if p.Stage == Locate {
		target := strings.TrimSpace(p.Target)
		if err := p.Locators.Validate(); err != nil {
			return "", err
		}
		if err := validateText(task.LocatePrompt); err != nil {
			return "", err
		}
		if strings.HasPrefix(target, "{") {
			r, err := p.Locators.Parse(target)
			if err != nil {
				return "", err
			}
			if coordinateTarget.MatchString(r.Object) || coordinateTarget.MatchString(r.Target) {
				return "", ErrPoint
			}
			if r.Tool != locator.VLM {
				b, err := json.Marshal(r)
				return string(b), err
			}
			target = r.Target
		} else if task.ObservePrompt != "" && !p.Locators.VLMOnly() {
			return "", locator.ErrRequest
		}
		if target == "" || strings.ContainsAny(target, "\r\n\x00|") || coordinateTarget.MatchString(target) {
			return "", ErrPoint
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
	case "", Decide, Act:
		tools, err := p.mode().Locators(p.Locators)
		if err != nil {
			return "", err
		}
		s := Session{mode: p.mode(), task: task, scope: DesktopScope(), locators: tools}
		return s.renderDecisionPrompt(strings.TrimSpace(p.Reading), p.DebugDone)
	default:
		return "", ErrTask
	}
}

// Parse checks command syntax only. A model's reason is not independent proof.
func (p DecisionPreview) Parse(text string) (Decision, error) {
	tools, err := p.mode().Locators(p.Locators)
	if err != nil {
		return Decision{}, err
	}
	if p.Stage == Act {
		return parseJSONDecision(text, p.DebugDone, tools)
	}
	d, err := parseCommand(text, p.DebugDone)
	if err != nil && strings.Contains(text, "{") {
		return parseJSONDecision(text, p.DebugDone, tools)
	}
	if err != nil {
		return Decision{}, err
	}
	if _, err = requests(tools, d); err != nil {
		return Decision{}, err
	}
	return d, nil
}
