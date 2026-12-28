package rules

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"

	"github.com/qoli/WindowsAgent/internal/imagefx"
)

const ScreenParserRuntimeV1 = "screenparser-onnx-dml-v1"

var (
	ErrExternalRuntime    = errors.New("Action requires an external runtime")
	ErrUnsupportedRuntime = errors.New("unsupported Action runtime or completion")
)

// RuntimeSpec is the routing policy for a built-in Action runtime. Worker
// profiles are separate from Action runtimes. No Rule can register a handler.
type RuntimeSpec struct {
	Completion   string
	Worker       string
	Script       bool
	Sequence     bool
	InternalOnly bool
	External     bool
}

var actionRuntimes = map[string]RuntimeSpec{
	ObservationRuntimeV1:            {Completion: CompletionReturn, Script: true, Sequence: true},
	PureDecisionRuntimeV1:           {Completion: CompletionReturn, InternalOnly: true},
	PpOcrActionRuntimeV1:            {Completion: CompletionReturn, Worker: PpOcrWorkerRuntimeV1, Sequence: true},
	PpOcrTextRegionsActionRuntimeV1: {Completion: CompletionReturn, Worker: PpOcrTextRegionsWorkerRuntimeV1, Sequence: true},
	WindowsKeyActionRuntimeV1:       {Completion: CompletionReturn, Sequence: true},
	WindowsPointerActionRuntimeV1:   {Completion: CompletionReturn, Sequence: true},
	CompositeActionRuntimeV1:        {Completion: CompletionReturn, Sequence: true},
	StreamingActionRuntimeV1:        {Completion: CompletionStream, Sequence: true},
	ScreenParserRuntimeV1:           {Completion: CompletionReturn, External: true},
}

// ActionRuntimes returns a detached copy for the launcher's handler audit.
func ActionRuntimes() map[string]RuntimeSpec { return maps.Clone(actionRuntimes) }

// InvocationSupport describes supported routes, not installation or health.
type InvocationSupport struct {
	Mode      string `json:"mode"`
	ActionAPI bool   `json:"actionApi"`
	ScriptAPI bool   `json:"scriptApi"`
}

// RuntimeSpec checks the declaration independently of package and process state.
func (a Action) RuntimeSpec() (RuntimeSpec, error) {
	spec, ok := actionRuntimes[a.Runtime]
	if !ok || spec.Completion != a.Execution.Completion || (spec.InternalOnly && a.Exposure != ActionExposureInternal) {
		return RuntimeSpec{}, fmt.Errorf("%w: %s (%s, %s)", ErrUnsupportedRuntime, a.ID, a.Runtime, a.Execution.Completion)
	}
	return spec, nil
}

func (a Action) support() InvocationSupport {
	spec, err := a.RuntimeSpec()
	if err != nil {
		return InvocationSupport{Mode: "unsupported"}
	}
	if spec.External {
		return InvocationSupport{Mode: "external"}
	}
	if a.Exposure == ActionExposureInternal {
		return InvocationSupport{Mode: "internal"}
	}
	return InvocationSupport{Mode: "agent", ActionAPI: true, ScriptAPI: spec.Script}
}

// CheckRuntime validates even internal dispatches against the host's policy,
// never trusting serialized catalog metadata supplied by a caller.
func (a Action) CheckRuntime() error {
	spec, err := a.RuntimeSpec()
	if err != nil {
		return err
	}
	if spec.External {
		return fmt.Errorf("%w: %s (%s)", ErrExternalRuntime, a.ID, a.Runtime)
	}
	return nil
}

// SharedFiles lists Rule-relative assets outside the Action directory.
// Projection and lazy snapshot materialization must use the same closure.
func (a ActionDeclaration) SharedFiles(manifest []byte) ([]string, error) {
	if a.Runtime != PpOcrActionRuntimeV1 && a.Runtime != PpOcrTextRegionsActionRuntimeV1 {
		return nil, nil
	}
	var m struct {
		Preprocessing json.RawMessage `json:"preprocessing"`
	}
	if err := json.Unmarshal(manifest, &m); err != nil {
		return nil, err
	}
	c, err := imagefx.Parse(m.Preprocessing, a.Runtime == PpOcrTextRegionsActionRuntimeV1)
	if err != nil {
		return nil, err
	}
	return c.Files(), nil
}
