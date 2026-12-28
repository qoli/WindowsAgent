package actionlaunch

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/keybinding/builtin"
	"github.com/qoli/WindowsAgent/internal/ocraction"
	"github.com/qoli/WindowsAgent/internal/ocrregionsaction"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/puredecision"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
	"github.com/qoli/WindowsAgent/internal/scriptpackage"
	"github.com/qoli/WindowsAgent/internal/streamaction"
)

// Inspection contains the contract and static dependencies of one package.
// Only Actions with access to action.* expose an entrypoint for graph analysis.
type Inspection struct {
	Title                     string
	InputSchema, OutputSchema []byte
	Entrypoint                string
	Script                    []byte
	Decisions                 []DecisionDependency
	Profiles                  []ProfileDependency
}

type DecisionDependency struct{ Primitive, ActionID string }
type ProfileDependency struct{ ID, Runtime string }

type runtimeCall struct {
	executor *Executor
	action   rules.Action
	inv      scriptlaunch.Invocation
	reporter streamaction.Reporter
}

type runtimeBinding struct {
	inspect func(rules.Action) (Inspection, error)
	execute func(context.Context, runtimeCall) (json.RawMessage, error)
}

// Pair each native package type with one loader used by preflight, the
// offline checker, and live execution. A package is never shared across calls.
func bind[P any](load func(rules.Action) (P, error), inspect func(rules.Action, P) (Inspection, error), execute func(context.Context, runtimeCall, P) (json.RawMessage, error)) runtimeBinding {
	return runtimeBinding{
		inspect: func(a rules.Action) (Inspection, error) {
			pkg, err := load(a)
			if err != nil {
				return Inspection{}, err
			}
			return inspect(a, pkg)
		},
		execute: func(ctx context.Context, c runtimeCall) (json.RawMessage, error) {
			pkg, err := load(c.action)
			if err != nil {
				return nil, fmt.Errorf("load %s Action %q: %w", c.action.Runtime, c.action.ID, err)
			}
			return execute(ctx, c, pkg)
		},
	}
}

func byRoot[P any](load func(string) (P, error)) func(rules.Action) (P, error) {
	return func(a rules.Action) (P, error) { return load(a.Root) }
}

func byRuleRoot[P any](load func(string, string) (P, error)) func(rules.Action) (P, error) {
	return func(a rules.Action) (P, error) { return load(a.Root, a.RuleRoot) }
}

// The dependency direction is rules <- runtime implementations <- launcher.
// Check both halves of every built-in registration before serving requests.
// There is deliberately no mutable registration or plugin API.
var runtimes map[string]runtimeBinding

func init() {
	starlark := bind(byRoot(streamaction.Load), inspectStarlark, runStarlark)
	runtimes = map[string]runtimeBinding{
		rules.ObservationRuntimeV1: {
			inspect: func(a rules.Action) (Inspection, error) {
				pkg, err := loadScript(a)
				if err != nil {
					return Inspection{}, err
				}
				return inspectScript(a, pkg)
			},
			// The isolated observation Job owns live loading and revalidation.
			execute: func(ctx context.Context, c runtimeCall) (json.RawMessage, error) {
				return c.executor.observe(ctx, c.inv)
			},
		},
		rules.PureDecisionRuntimeV1:           bind(loadScript, inspectDecision, runDecision),
		rules.WindowsKeyActionRuntimeV1:       bind(loadKey, inspectKey, runKey),
		rules.WindowsPointerActionRuntimeV1:   bind(loadPointer, inspectPointer, runPointer),
		rules.PpOcrActionRuntimeV1:            bind(byRuleRoot(ocraction.LoadForRule), inspectOCR, runOCR),
		rules.PpOcrTextRegionsActionRuntimeV1: bind(byRuleRoot(ocrregionsaction.LoadForRule), inspectRegions, runRegions),
		rules.CompositeActionRuntimeV1:        starlark,
		rules.StreamingActionRuntimeV1:        starlark,
		rules.ScreenParserRuntimeV1:           {inspect: inspectScreenParser},
	}
	specs := rules.ActionRuntimes()
	if len(specs) != len(runtimes) {
		panic("Action handler count differs from runtime catalog")
	}
	for id, spec := range specs {
		handler := runtimes[id]
		if handler.inspect == nil || (handler.execute == nil) != spec.External {
			panic("incomplete Action runtime registration: " + id)
		}
	}
}

// Inspect validates a package without starting its runtime. External Actions
// have a discovery contract but no Agent-side execution handler.
func Inspect(a rules.Action) (Inspection, error) {
	if _, err := a.RuntimeSpec(); err != nil {
		return Inspection{}, err
	}
	data, err := runtimes[a.Runtime].inspect(a)
	if err != nil {
		return Inspection{}, fmt.Errorf("load %s Action %q: %w", a.Runtime, a.ID, err)
	}
	return data, nil
}

func loadScript(a rules.Action) (*scriptpackage.Package, error) {
	return scriptpackage.Load(a.Root, a.ID)
}

func inspectScript(_ rules.Action, p *scriptpackage.Package) (Inspection, error) {
	return Inspection{Title: p.Manifest.Title, InputSchema: p.InputSchema, OutputSchema: p.OutputSchema}, nil
}

func inspectDecision(a rules.Action, p *scriptpackage.Package) (Inspection, error) {
	if err := puredecision.Validate(p); err != nil {
		return Inspection{}, err
	}
	return inspectScript(a, p)
}

func runDecision(ctx context.Context, c runtimeCall, p *scriptpackage.Package) (json.RawMessage, error) {
	return puredecision.Run(ctx, p, c.inv.Inputs)
}

func loadKey(a rules.Action) (*inputaction.Package, error) {
	catalog, err := (builtin.Options{}).Registry()
	if err != nil {
		return nil, err
	}
	p, err := inputaction.LoadForRule(a.Root, a.RuleID, catalog)
	if err != nil {
		return nil, err
	}
	if err := p.ValidateExposure(a.Exposure == rules.ActionExposureInternal); err != nil {
		return nil, err
	}
	return p, nil
}

func inspectKey(_ rules.Action, p *inputaction.Package) (Inspection, error) {
	return Inspection{Title: p.Manifest.Title, InputSchema: p.InputSchema, OutputSchema: p.OutputSchema}, nil
}

func runKey(ctx context.Context, c runtimeCall, p *inputaction.Package) (json.RawMessage, error) {
	return c.executor.input.Run(ctx, p, c.inv.Inputs, c.action.RuleID)
}

func loadPointer(a rules.Action) (*pointeraction.Package, error) {
	p, err := pointeraction.Load(a.Root)
	if err != nil {
		return nil, err
	}
	if err := p.ValidateExposure(a.Exposure == rules.ActionExposureInternal); err != nil {
		return nil, err
	}
	return p, nil
}

func inspectPointer(_ rules.Action, p *pointeraction.Package) (Inspection, error) {
	return Inspection{Title: p.Manifest.Title, InputSchema: p.InputSchema, OutputSchema: p.OutputSchema}, nil
}

func runPointer(ctx context.Context, c runtimeCall, p *pointeraction.Package) (json.RawMessage, error) {
	return c.executor.pointer.Run(ctx, p, c.inv.Inputs, c.action.RuleID)
}

func inspectStarlark(_ rules.Action, p *streamaction.Package) (Inspection, error) {
	return Inspection{Title: p.Manifest.Title, InputSchema: p.InputSchema, OutputSchema: p.OutputSchema, Entrypoint: p.Manifest.Entrypoint, Script: p.Script}, nil
}

func runStarlark(ctx context.Context, c runtimeCall, p *streamaction.Package) (json.RawMessage, error) {
	reporter := c.reporter
	if reporter == nil {
		reporter = denyCompositeEvents{}
	}
	parent := c.inv
	parent.Inputs = nil
	e := c.executor
	e.bindings = append(e.bindings[:len(e.bindings):len(e.bindings)], parent)
	return (streamaction.Runner{}).Run(ctx, p, c.inv.Inputs, childCaller{executor: e, parent: c.action, reporter: c.reporter}, reporter)
}

func inspectSchemas(a rules.Action, title, input, output string) (Inspection, error) {
	schema, err := readContractSchema(a.Root, input)
	if err != nil {
		return Inspection{}, fmt.Errorf("input schema: %w", err)
	}
	result, err := readContractSchema(a.Root, output)
	if err != nil {
		return Inspection{}, fmt.Errorf("output schema: %w", err)
	}
	return Inspection{Title: title, InputSchema: schema, OutputSchema: result}, nil
}

func inspectOCR(a rules.Action, p ocraction.Config) (Inspection, error) {
	info, err := inspectSchemas(a, p.Title, p.InputSchema, p.OutputSchema)
	if err != nil {
		return Inspection{}, err
	}
	if p.Cascade != nil {
		info.Decisions = append(info.Decisions, DecisionDependency{"ocr.cascade.decisionAction", p.Cascade.DecisionActionID})
	}
	if p.CropDecisionActionID != "" {
		info.Decisions = append(info.Decisions, DecisionDependency{"ocr.cropDecisionAction", p.CropDecisionActionID})
	}
	return info, nil
}

func runOCR(ctx context.Context, c runtimeCall, p ocraction.Config) (json.RawMessage, error) {
	return c.executor.runOCR(ctx, c.action, c.inv.Inputs, p)
}

func inspectRegions(a rules.Action, p ocrregionsaction.Config) (Inspection, error) {
	info, err := inspectSchemas(a, p.Title, p.InputSchema, p.OutputSchema)
	if err != nil {
		return Inspection{}, err
	}
	if r := p.LineRefinement; r != nil {
		info.Decisions = []DecisionDependency{{"ocr.lineRefinement.decisionAction", r.DecisionActionID}}
		info.Profiles = []ProfileDependency{{r.RuntimeProfile, rules.PpOcrWorkerRuntimeV1}}
	}
	return info, nil
}

func runRegions(ctx context.Context, c runtimeCall, p ocrregionsaction.Config) (json.RawMessage, error) {
	return c.executor.runOCRTextRegions(ctx, c.action, c.inv.Inputs, p)
}
