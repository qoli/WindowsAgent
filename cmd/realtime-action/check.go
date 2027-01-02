package main

import (
	"encoding/json"

	"github.com/qoli/WindowsAgent/internal/modelapi"
	"github.com/qoli/WindowsAgent/internal/qwen4"
	"github.com/qoli/WindowsAgent/internal/realtime"
)

// A check may be shared with an operator. Only use public identities and
// allowlisted values. Neither the private layers nor the plans are serialized.
type resolution struct {
	plan     realtime.InferencePlan
	Mode     realtime.Mode                   `json:"mode"`
	Full     bool                            `json:"full"`
	Active   []realtime.Stage                `json:"activeTools"`
	Warnings []string                        `json:"warnings,omitempty"`
	Fields   map[string]map[string]fieldInfo `json:"fields"`
	Rejected map[string]string               `json:"rejections,omitempty"`
}
type fieldInfo struct {
	Source  string `json:"source"`
	Value   any    `json:"value"`
	ResetBy string `json:"resetBy,omitempty"`
}

func describe(l layer, p realtime.InferencePlan) map[string]fieldInfo {
	out := make(map[string]fieldInfo)
	set := func(name string, value any, origin string) {
		info := fieldInfo{Source: origin, Value: value}
		if entry, ok := l[name]; ok {
			if string(entry.raw) == "null" {
				info.ResetBy = entry.source
			} else {
				info.Source = entry.source
				info.ResetBy = entry.resetBy
			}
		}
		out[name] = info
	}
	for name, v := range l {
		var value any = "[redacted]"
		if string(v.raw) == "null" {
			value = nil
		} else if v.raw[0] != '"' && v.raw[0] != '{' {
			// Numeric inputs are useful even when diagnosing invalid ranges.
			value = v.raw
		} else if p != nil {
			switch name {
			case "logitBias", "expectedResponseModel", "reasoningMode", "verbosity",
				"serviceTier", "imageContextCompression", "promptCacheMode",
				"promptCacheTtl", "promptCacheRetention":
				value = v.raw
			}
		}
		set(name, value, "provider")
	}
	if p == nil {
		return out
	}
	id := p.Identity()
	set("model", id.Model, "provider")
	set("api", id.API, "default")
	set("width", id.Width, "default")
	set("height", id.Height, "default")
	set("maxOutputTokens", id.MaxOutputTokens, "default")
	if id.ReasoningEffort != "" {
		set("reasoningEffort", id.ReasoningEffort, "provider")
	} else {
		set("reasoningEffort", nil, "provider")
	}
	if id.API == "qwen4" {
		if id.TimeoutMS == 0 {
			set("timeoutMs", nil, "episode")
		}
		raw, _ := json.Marshal((qwen4.Sampling{}).WithDefaults())
		var defaults map[string]json.RawMessage
		_ = json.Unmarshal(raw, &defaults)
		for k, value := range defaults {
			if l[k].raw == nil || string(l[k].raw) == "null" {
				set(k, value, "provider")
			}
		}
	} else {
		set("imageDetail", id.ImageDetail, "provider")
		set("timeoutMs", id.TimeoutMS, "provider")
		if id.API == modelapi.ChatCompletions {
			set("maxTokensField", id.MaxTokensField, "provider")
		}
	}
	return out
}

func (r *resolution) localOnly() bool {
	for _, p := range realtime.ToolIdentities(r.plan) {
		if p.API != "qwen4" {
			return false
		}
	}
	return true
}
