package main

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"reflect"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/modelapi"
	"github.com/qoli/WindowsAgent/internal/qwen4"
	"github.com/qoli/WindowsAgent/internal/realtime"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

type inferenceConfig struct {
	modelapi.Config
	Tools         map[realtime.Stage]json.RawMessage `json:"tools,omitempty"`
	CustomVision  *bool                              `json:"customVision,omitempty"`
	Vision        string                             `json:"vision,omitempty"`
	StrataProfile string                             `json:"strataProfile,omitempty"`
}

// Config belongs to the local launcher. Task documents cannot opt into
// external processing, select a credential or change models.
var invalidProfile = errors.New("invalid inference config: use exact nonempty fields, including api and model")

func readInference(path string) (inferenceConfig, error) {
	var c inferenceConfig
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return c, invalidProfile
	}
	f, err := os.Open(path)
	if err != nil {
		return c, invalidProfile
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err != nil || len(b) > 1<<20 || !utf8.Valid(b) || strictjson.Validate(b) != nil {
		return c, invalidProfile
	}
	return decodeInference(b)
}

func decodeInference(b []byte) (inferenceConfig, error) {
	var c inferenceConfig
	// Round-trip before defaults to catch case aliases, unknown fields,
	// nulls, zero overrides and accidental in-file secrets without echoing them.
	if json.Unmarshal(b, &c) != nil || c.API == "" || c.Model == "" {
		return c, invalidProfile
	}
	var got, want map[string]any
	encoded, _ := json.Marshal(c)
	if json.Unmarshal(b, &got) != nil || json.Unmarshal(encoded, &want) != nil || !reflect.DeepEqual(got, want) {
		return c, invalidProfile
	}
	return c, nil
}

func resolveInference(fs *flag.FlagSet, path string, cli inferenceConfig, reuse bool) (realtime.InferencePlan, error) {
	c := cli
	if path != "" {
		file, err := readInference(path)
		if err != nil {
			return nil, err
		}
		file.defaults()
		// Reuse the same option definitions for overrides. Non-inference flags
		// (notably --enable-input) never participate in profile resolution.
		overrides := flag.NewFlagSet("overrides", flag.ContinueOnError)
		overrides.SetOutput(io.Discard)
		c.flags(overrides)
		c = file
		fs.Visit(func(f *flag.Flag) {
			if overrides.Lookup(f.Name) != nil && err == nil {
				err = overrides.Set(f.Name, f.Value.String())
			}
		})
		if err != nil {
			return nil, errors.New("invalid inference override")
		}
	}
	return resolveTools(c, path, reuse)
}

func (c *inferenceConfig) defaults() {
	if c.Width == 0 {
		c.Width = 960
	}
	if c.Height == 0 {
		c.Height = 544
	}
	if c.MaxOutputTokens == 0 {
		c.MaxOutputTokens = realtime.MaxTokens
	}
}

func (c inferenceConfig) inspect(reuse, singleFrame bool) (realtime.InferencePlan, error) {
	if c.MaxOutputTokens < 1 {
		return nil, errors.New("maxOutputTokens must be positive")
	}
	if c.API == "qwen4" {
		if c.ReasoningEffort != "" && c.ReasoningEffort != "off" {
			return nil, errors.New("local Qwen4 reasoning is always off")
		}
		if c.APIKeyEnv != "" || c.EnvFile != "" || c.Endpoint != "" || c.ImageDetail != "" || c.ResponseOptions != (modelapi.ResponseOptions{}) || c.ChatOptions != (modelapi.ChatOptions{}) {
			return nil, errors.New("remote options cannot be used with qwen4")
		}
		custom := c.CustomVision != nil && *c.CustomVision
		if custom && c.Vision == "" {
			return nil, errors.New("customVision requires an absolute --vision executable")
		}
		return qwen4.Inspect(qwen4.Config{
			StrataVision: !custom, SingleFrame: singleFrame,
			ModelDir: c.Model, VisionExecutable: c.Vision, StrataProfile: c.StrataProfile, Width: c.Width, Height: c.Height,
			Sampling: c.Sampling, MaxOutputTokens: c.MaxOutputTokens, TimeoutMS: c.TimeoutMS,
		})
	}
	if reuse || c.CustomVision != nil || c.Vision != "" || c.StrataProfile != "" {
		return nil, errors.New("custom-vision, vision, strata-profile and reuse-identical require qwen4")
	}
	return modelapi.Inspect(c.Config)
}
