package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/qoli/WindowsAgent/internal/realtime"
)

// Tool overrides are applied at field granularity. Keep JSON numbers intact
// (including uint64 seeds) and replace maps such as logitBias as a unit.
func resolveTools(base inferenceConfig, path string, reuse bool) (realtime.InferencePlan, error) {
	tools := base.Tools
	base.Tools = nil
	if len(tools) == 0 {
		return base.inspect(reuse, false)
	}
	order := realtime.InferenceTools()
	for name := range tools {
		if !slices.Contains(order, name) {
			return nil, errors.New("unknown tool in inference config")
		}
	}
	files := make(map[string]inferenceConfig)
	plans := make(map[string]realtime.InferencePlan)
	inspect := func(c inferenceConfig, single bool) (realtime.InferencePlan, error) {
		b, err := json.Marshal(c)
		if err != nil {
			return nil, invalidProfile
		}
		// Full private equality is required for sharing, even when a public
		// fingerprint omits endpoint credential references. Only the native
		// stability plan needs the larger four-image context reservation.
		key := string(b)
		if c.API == "qwen4" && !single {
			key += ":window"
		}
		if p := plans[key]; p != nil {
			return p, nil
		}
		p, err := c.inspect(reuse, single)
		if err != nil {
			return nil, err
		}
		plans[key] = p
		return p, nil
	}
	_, customStability := tools[realtime.Stability]
	root, err := inspect(base, customStability)
	if err != nil {
		return nil, err
	}
	resolved := make(map[realtime.Stage]realtime.InferencePlan)
	for _, stage := range order {
		raw, ok := tools[stage]
		if !ok {
			continue
		}
		c, err := toolConfig(base, raw, path, files)
		if err == nil {
			resolved[stage], err = inspect(c, stage != realtime.Stability)
		}
		if err != nil {
			return nil, fmt.Errorf("tools.%s: %w", stage, err)
		}
	}
	return realtime.WithTools(root, resolved)
}

func toolConfig(base inferenceConfig, raw json.RawMessage, path string, files map[string]inferenceConfig) (inferenceConfig, error) {
	var patch map[string]json.RawMessage
	if json.Unmarshal(raw, &patch) != nil || len(patch) == 0 || patch["tools"] != nil {
		return inferenceConfig{}, invalidProfile
	}
	if name, ok := patch["profile"]; ok {
		var file string
		if json.Unmarshal(name, &file) != nil || file == "" {
			return inferenceConfig{}, errors.New("invalid tool profile path")
		}
		if !filepath.IsAbs(file) {
			if path == "" {
				return inferenceConfig{}, errors.New("relative tool profile needs --config")
			}
			file = filepath.Join(filepath.Dir(path), file)
		}
		file = filepath.Clean(file)
		selected, seen := files[file]
		if !seen {
			var err error
			selected, err = readInference(file)
			if err != nil {
				return inferenceConfig{}, err
			}
			if selected.Tools != nil {
				return inferenceConfig{}, errors.New("a referenced profile cannot contain tools")
			}
			selected.defaults()
			files[file] = selected
		}
		base = selected
		delete(patch, "profile")
	}
	var change struct{ API, Model, Endpoint string }
	if json.Unmarshal(raw, &change) != nil {
		return inferenceConfig{}, invalidProfile
	}
	if change.API != "" && change.API != base.API {
		// A new protocol must explicitly select its model. Never copy a key,
		// endpoint, local path, effort or sampler across providers.
		var clean inferenceConfig
		clean.Width, clean.Height = base.Width, base.Height
		clean.MaxOutputTokens, clean.TimeoutMS = base.MaxOutputTokens, base.TimeoutMS
		base = clean
	} else if change.Endpoint != "" && change.Endpoint != base.Endpoint {
		base.APIKeyEnv, base.EnvFile, base.APIKeyFile, base.ExpectedResponseModel = "", "", "", ""
	}
	if change.Model != "" && change.Model != base.Model {
		base.ExpectedResponseModel = ""
	}
	if patch["apiKeyFile"] != nil {
		base.APIKeyEnv, base.EnvFile = "", ""
	}
	if patch["apiKeyEnv"] != nil || patch["envFile"] != nil {
		base.APIKeyFile = ""
	}
	doc, err := json.Marshal(base)
	if err != nil {
		return inferenceConfig{}, invalidProfile
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(doc, &fields) != nil {
		return inferenceConfig{}, invalidProfile
	}
	for k, v := range patch {
		fields[k] = v
	}
	doc, err = json.Marshal(fields)
	if err != nil {
		return inferenceConfig{}, invalidProfile
	}
	c, err := decodeInference(doc)
	if err != nil || c.Tools != nil {
		return inferenceConfig{}, invalidProfile
	}
	return c, nil
}
