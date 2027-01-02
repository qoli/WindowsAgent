package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/modelapi"
	"github.com/qoli/WindowsAgent/internal/qwen4"
	"github.com/qoli/WindowsAgent/internal/realtime"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

type inferenceConfig struct {
	modelapi.Config
	Mode          string                             `json:"mode,omitempty"`
	Tools         map[realtime.Stage]json.RawMessage `json:"tools,omitempty"`
	StrataProfile string                             `json:"strataProfile,omitempty"`
}

func inferenceDefaults() inferenceConfig {
	return inferenceConfig{Config: modelapi.Config{Width: 960, Height: 544, MaxOutputTokens: realtime.MaxTokens}}
}

func (c inferenceConfig) inspect(singleFrame bool) (realtime.InferencePlan, error) {
	if c.API == "qwen4" {
		if c.APIKeyEnv != "" || c.EnvFile != "" || c.Endpoint != "" || c.ImageDetail != "" || c.ResponseOptions != (modelapi.ResponseOptions{}) || c.ChatOptions != (modelapi.ChatOptions{}) {
			return nil, errors.New("remote options cannot be used with qwen4")
		}
		return qwen4.Inspect(qwen4.Config{
			SingleFrame: singleFrame,
			ModelDir:    c.Model, StrataProfile: c.StrataProfile, Width: c.Width, Height: c.Height,
			ReasoningEffort: c.ReasoningEffort, Sampling: c.Sampling, MaxOutputTokens: c.MaxOutputTokens, TimeoutMS: c.TimeoutMS,
		})
	}
	if c.StrataProfile != "" {
		return nil, errors.New("strataProfile requires qwen4")
	}
	return modelapi.Inspect(c.Config)
}

// Treat a layer as a patch, not as a partially defaulted provider config.
// Retain the exact JSON until the last merge (including uint64 seeds and 0).
type setting struct {
	raw     json.RawMessage
	source  string
	resetBy string
}
type layer map[string]setting
type document struct {
	mode  realtime.Mode
	base  layer
	tools map[realtime.Stage]layer
}

type schema map[string]parameter

func (l layer) text(k string) string {
	var value string
	_ = json.Unmarshal(l[k].raw, &value)
	return value
}

func (s schema) read(file, source string, referenced bool) (document, error) {
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return document{}, fmt.Errorf("%s: expected a readable profile file of at most 1 MiB", source)
	}
	f, err := os.Open(file)
	if err != nil {
		return document{}, fmt.Errorf("%s: cannot open profile", source)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err != nil || len(data) > 1<<20 || !utf8.Valid(data) || strictjson.Validate(data) != nil {
		return document{}, fmt.Errorf("%s: expected valid UTF-8 JSON without duplicate keys", source)
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil || len(raw) == 0 {
		return document{}, fmt.Errorf("%s: expected a nonempty configuration object", source)
	}
	if referenced && raw["tools"] != nil {
		return document{}, fmt.Errorf("%s: referenced profiles cannot contain tools", source)
	}
	if referenced && raw["mode"] != nil {
		return document{}, fmt.Errorf("%s: mode belongs to the root configuration", source)
	}
	return s.parse(raw, source)
}

func (s schema) parse(raw map[string]json.RawMessage, source string) (document, error) {
	var d document
	if value, ok := raw["mode"]; ok {
		delete(raw, "mode")
		if json.Unmarshal(value, &d.mode) != nil || d.mode != realtime.Staged && d.mode != realtime.Direct {
			return d, fmt.Errorf("%s.mode: expected staged or direct", source)
		}
	}
	if value, ok := raw["tools"]; ok {
		delete(raw, "tools")
		var stages map[realtime.Stage]map[string]json.RawMessage
		if json.Unmarshal(value, &stages) != nil || len(stages) == 0 {
			return d, fmt.Errorf("%s.tools: expected a nonempty object of tool patches", source)
		}
		d.tools = make(map[realtime.Stage]layer)
		for _, name := range slices.Sorted(maps.Keys(stages)) {
			if !slices.Contains(realtime.KnownTools(), name) {
				return d, fmt.Errorf("%s.tools: unknown inference tool %q", source, name)
			}
			path := source + ".tools." + string(name)
			if len(stages[name]) == 0 {
				return d, fmt.Errorf("%s: empty tool patch", path)
			}
			over, err := s.fields(stages[name], path, true)
			if err != nil {
				return d, err
			}
			d.tools[name] = over
		}
	}
	base, err := s.fields(raw, source, false)
	d.base = base
	return d, err
}

// Flat profiles and optional groups use the same field catalogue. Never
// silently pick one when a parameter is supplied twice in the same layer.
func (s schema) fields(raw map[string]json.RawMessage, source string, tool bool) (layer, error) {
	out := make(layer)
	add := func(k, group, path string, v json.RawMessage) error {
		if group == "reasoning" {
			switch k {
			case "effort":
				k = "reasoningEffort"
			case "mode":
				k = "reasoningMode"
			}
		}
		if prev, ok := out[k]; ok {
			return fmt.Errorf("%s: also set by %s", path, prev.source)
		}
		p, ok := s[k]
		switch {
		case k == "profile" && group == "" && tool:
			var file string
			if json.Unmarshal(v, &file) != nil || file == "" {
				return fmt.Errorf("%s: expected profile path", path)
			}
		case (k == "vision" || k == "customVision") && group == "":
			// Only the inactive legacy path can be migrated. Never reinterpret
			// an MLX executable as the upstream model's vision provider.
			var file string
			if strings.HasPrefix(source, "cli.") || k == "customVision" && string(v) != "false" || k == "vision" && (json.Unmarshal(v, &file) != nil || !filepath.IsAbs(file)) {
				return fmt.Errorf("%s: custom vision is retired, use the model's Strata profile", path)
			}
		case !ok || k == "tools" || k == "mode" || group != "" && p.Group != group:
			return fmt.Errorf("%s: unknown or misplaced inference field", path)
		case string(v) == "null":
			if !tool || !p.resettable() {
				return fmt.Errorf("%s: null is not allowed", path)
			}
		default:
			dst := reflect.New(p.destination)
			if json.Unmarshal(v, dst.Interface()) != nil || (p.Type == "string" && dst.Elem().String() == "") {
				return fmt.Errorf("%s: expected a nonempty %s", path, p.Type)
			}
			if k == "logitBias" {
				if err := (jsonOption{dst.Interface()}).Set(string(v)); err != nil {
					return fmt.Errorf("%s: expected a nonempty map of token IDs to numbers", path)
				}
			}
		}
		out[k] = setting{raw: v, source: path}
		return nil
	}
	for _, key := range slices.Sorted(maps.Keys(raw)) {
		path := source + "." + key
		if key == "language" || key == "sampling" || key == "reasoning" {
			var group map[string]json.RawMessage
			if json.Unmarshal(raw[key], &group) != nil || len(group) == 0 {
				return nil, fmt.Errorf("%s: expected a nonempty object", path)
			}
			for _, k := range slices.Sorted(maps.Keys(group)) {
				if err := add(k, key, path+"."+k, group[k]); err != nil {
					return nil, err
				}
			}
		} else if err := add(key, "", path, raw[key]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (p parameter) resettable() bool {
	switch p.Field {
	case "", "tools", "mode", "api", "model", "strataProfile", "endpoint", "apiKeyFile", "apiKeyEnv", "envFile":
		return false
	}
	return true
}

// An override can rebind a tool directly or through its inherited defaults.
// In both cases discard bindings belonging to the previous destination.
func (l layer) rebind(previous, next layer) {
	if api := previous.text("api"); api != "" && api != next.text("api") {
		for k := range l {
			switch k {
			case "width", "height", "maxOutputTokens", "timeoutMs":
			default:
				delete(l, k)
			}
		}
	} else if previous.text("endpoint") != next.text("endpoint") {
		for _, k := range []string{"apiKeyEnv", "envFile", "apiKeyFile", "expectedResponseModel"} {
			delete(l, k)
		}
	} else if previous.text("model") != next.text("model") {
		delete(l, "expectedResponseModel")
	}
}

func (l layer) merge(patch layer) layer {
	out := maps.Clone(l)
	if out == nil {
		out = make(layer)
	}
	next := layer{"api": l["api"], "endpoint": l["endpoint"], "model": l["model"]}
	maps.Copy(next, patch)
	out.rebind(l, next)
	if patch["apiKeyFile"].raw != nil {
		delete(out, "apiKeyEnv")
		delete(out, "envFile")
	}
	if patch["apiKeyEnv"].raw != nil || patch["envFile"].raw != nil {
		delete(out, "apiKeyFile")
	}
	maps.Copy(out, patch)
	return out
}

func (l layer) decode() (inferenceConfig, error) {
	c := inferenceDefaults()
	fields := make(map[string]json.RawMessage)
	for k, v := range l {
		if string(v.raw) != "null" {
			fields[k] = v.raw
		}
	}
	raw, err := json.Marshal(fields)
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return c, errors.New("invalid inference settings")
	}
	if c.API == "" {
		return c, errors.New("api is required")
	}
	if c.Model == "" {
		return c, errors.New("model is required for the selected API")
	}
	if c.MaxOutputTokens < 1 {
		return c, fmt.Errorf("%s: must be positive", l["maxOutputTokens"].source)
	}
	if fields["timeoutMs"] != nil && c.TimeoutMS < 1 {
		return c, fmt.Errorf("%s: must be positive", l["timeoutMs"].source)
	}
	return c, nil
}
