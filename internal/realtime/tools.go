package realtime

import (
	"context"
	"errors"
	"io"
	"maps"
	"slices"

	"github.com/qoli/WindowsAgent/internal/qwen4"
)

// InferenceTools includes all reachable branches, even when a particular
// frame requires no pointer location.
func InferenceTools() []Stage {
	return []Stage{Stability, Observe, Decide, Locate}
}

// LivePlan requires a complete mapping. Decide supplies the summary identity
// for readers that only understand a single model. No implicit worker is added.
func LivePlan(resolved map[Stage]InferencePlan) (InferencePlan, error) {
	return PlanForLocators(resolved, true)
}

// PlanForLocators excludes the VLM worker entirely when unavailable to Decide.
func PlanForLocators(resolved map[Stage]InferencePlan, vlm bool) (InferencePlan, error) {
	stages := InferenceTools()
	if !vlm {
		stages = slices.DeleteFunc(stages, func(s Stage) bool { return s == Locate })
	}
	for _, stage := range stages {
		if _, nested := resolved[stage].(*toolPlan); nested || resolved[stage] == nil {
			return nil, ErrTask
		}
	}
	if len(resolved) != len(stages) {
		return nil, ErrTask
	}
	return &toolPlan{InferencePlan: resolved[Decide], plans: maps.Clone(resolved)}, nil
}

type toolPlan struct {
	InferencePlan
	plans map[Stage]InferencePlan
}

// WithTools fills missing stages from base and snapshots the override table.
// The summary identity describes the effective Decide plan.
func WithTools(base InferencePlan, overrides map[Stage]InferencePlan) (InferencePlan, error) {
	if base == nil {
		return nil, ErrTask
	}
	if len(overrides) == 0 {
		return base, nil
	}
	if _, nested := base.(*toolPlan); nested {
		return nil, errors.New("nested tool plans are not supported")
	}
	keys := InferenceTools()
	p := &toolPlan{plans: make(map[Stage]InferencePlan, len(keys))}
	for _, stage := range keys {
		p.plans[stage] = base
	}
	for stage, plan := range overrides {
		if _, nested := plan.(*toolPlan); nested || !slices.Contains(keys, stage) || plan == nil {
			return nil, errors.New("invalid inference tool")
		}
		p.plans[stage] = plan
	}
	p.InferencePlan = p.plans[Decide]
	return p, nil
}

func (p *toolPlan) StartEngine(ctx context.Context, stderr io.Writer) (qwen4.Engine, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	plans := make(map[string]qwen4.EnginePlan, len(p.plans))
	for stage, plan := range p.plans {
		plans[string(stage)] = plan
	}
	return qwen4.NewToolEngine(plans, stderr), nil
}

// ToolIdentities returns only public settings, never paths or key sources.
func ToolIdentities(plan InferencePlan) map[Stage]qwen4.Identity {
	p, ok := plan.(*toolPlan)
	if !ok {
		return nil
	}
	out := make(map[Stage]qwen4.Identity, len(p.plans))
	for stage, x := range p.plans {
		out[stage] = x.Identity()
	}
	return out
}

func (s *Session) selectTool(stage Stage) error {
	if s.tools == nil {
		return nil
	}
	stream, ok := s.stream.(interface{ SelectTool(string) error })
	if !ok {
		return ErrTask
	}
	return stream.SelectTool(string(stage))
}
