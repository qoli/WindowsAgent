package actionlaunch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
	"github.com/qoli/WindowsAgent/internal/strictjson"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Contract exposes both package schemas and compiles the input schema
// for validation before dispatch.
type Contract struct {
	Action       rules.Action
	Title        string
	InputSchema  json.RawMessage
	OutputSchema json.RawMessage
	input        *jsonschema.Schema
}

func (c Contract) ValidateInput(inputs map[string]any) error {
	if c.input == nil {
		return errors.New("Action input contract is not compiled")
	}
	if inputs == nil {
		return errors.New("Action inputs must be an object")
	}
	if err := c.input.Validate(inputs); err != nil {
		return fmt.Errorf("Action %s input schema: %w", c.Action.ID, err)
	}
	return nil
}

func (e *Executor) Contract(actionID string) (Contract, error) {
	return e.ContractFor(scriptlaunch.Invocation{Capability: actionID})
}

func (e *Executor) ContractFor(inv scriptlaunch.Invocation) (Contract, error) {
	actionID := inv.Capability
	if e == nil {
		return Contract{}, errors.New("Action executor is required")
	}
	action, err := inv.ResolveAction(e.rules)
	if err != nil {
		return Contract{}, fmt.Errorf("resolve Action %q: %w", actionID, err)
	}
	if err := action.CheckRuntime(); err != nil {
		return Contract{}, err
	}
	info, err := Inspect(action)
	if err != nil {
		return Contract{}, err
	}
	compiled, err := compileContractSchema(action.ID, info.InputSchema)
	if err != nil {
		return Contract{}, fmt.Errorf("compile Action %q input schema: %w", action.ID, err)
	}
	return Contract{
		Action: action, Title: info.Title, InputSchema: info.InputSchema, input: compiled,
		OutputSchema: info.OutputSchema,
	}, nil
}

// ValidateAction resolves and validates one invocation without executing it.
func (e *Executor) ValidateAction(invocation scriptlaunch.Invocation) (rules.Action, error) {
	contract, err := e.ContractFor(invocation)
	if err != nil {
		return rules.Action{}, err
	}
	if err := contract.ValidateInput(invocation.Inputs); err != nil {
		return rules.Action{}, err
	}
	return contract.Action, nil
}

func readContractSchema(root, name string) ([]byte, error) {
	info, err := os.Stat(filepath.Join(root, name))
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return nil, errors.New("schema must be one regular file at most 4 MiB")
	}
	return os.ReadFile(filepath.Join(root, name))
}

func compileContractSchema(actionID string, data []byte) (*jsonschema.Schema, error) {
	if err := strictjson.Validate(data); err != nil {
		return nil, err
	}
	document, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.UseLoader(denyContractSchemaLoader{})
	url := "https://windowsagent.invalid/action-sequence/" + actionID
	if err := compiler.AddResource(url, document); err != nil {
		return nil, err
	}
	return compiler.Compile(url)
}

type denyContractSchemaLoader struct{}

func (denyContractSchemaLoader) Load(url string) (any, error) {
	return nil, fmt.Errorf("external schema resource is forbidden: %s", url)
}
