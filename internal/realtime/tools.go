package realtime

import (
	"context"
	"errors"
	"io"
	"slices"

	"github.com/qoli/WindowsAgent/internal/qwen4"
)

// InferenceTools lists model calls, not input operations. Listing a stage
// does not enable any experimental or legacy tool.
func InferenceTools() []Stage {
	return []Stage{Stability, Observe, Decide, Locate, Refine, Inspect, Baseline, Zoom, Proof}
}

type toolPlan struct {
	InferencePlan
	plans map[Stage]InferencePlan
}

// WithTools snapshots the override table. The top-level identity continues
// to describe the base profile for existing manifest readers.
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
	p := &toolPlan{InferencePlan: base, plans: make(map[Stage]InferencePlan, len(keys))}
	for _, stage := range keys {
		p.plans[stage] = base
	}
	for stage, plan := range overrides {
		if _, nested := plan.(*toolPlan); nested || !slices.Contains(keys, stage) || plan == nil {
			return nil, errors.New("invalid inference tool")
		}
		p.plans[stage] = plan
	}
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
