package main

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"reflect"
	"slices"
	"strings"

	"github.com/qoli/WindowsAgent/internal/modelapi"
	"github.com/qoli/WindowsAgent/internal/realtime"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

// Optional numbers and token maps use JSON on both surfaces. Preserve 0 and
// replace an entire map when overriding a file (never merge token biases).
type jsonOption struct{ dst any }

func (o jsonOption) String() string {
	b, _ := json.Marshal(o.dst)
	if string(b) == "null" {
		return ""
	}
	return string(b)
}

func (o jsonOption) Set(raw string) error {
	invalid := errors.New("expected a JSON boolean, number or object")
	if len(raw) > 1<<20 || strictjson.Validate([]byte(raw)) != nil {
		return invalid
	}
	dst := reflect.ValueOf(o.dst).Elem()
	next := reflect.New(dst.Type())
	if json.Unmarshal([]byte(raw), next.Interface()) != nil || next.Elem().IsNil() {
		return invalid
	}
	if next.Elem().Kind() == reflect.Map {
		var got, want map[string]any
		b, _ := json.Marshal(next.Interface())
		if next.Elem().Len() == 0 || json.Unmarshal([]byte(raw), &got) != nil || json.Unmarshal(b, &want) != nil || !reflect.DeepEqual(got, want) {
			return invalid
		}
	}
	dst.Set(next.Elem())
	return nil
}

type parameter struct {
	Field       string   `json:"field"`
	Flag        string   `json:"flag"`
	APIs        []string `json:"apis"`
	Usage       string   `json:"usage"`
	Group       string   `json:"group"`
	Type        string   `json:"type"`
	destination reflect.Type
}

// One registration supplies CLI parsing, overrides and the discoverable
// catalogue. Model-specific support is checked by the selected provider.
func (c *inferenceConfig) flags(fs *flag.FlagSet) []parameter {
	local := []string{"qwen4"}
	remote := []string{modelapi.Realtime, modelapi.Responses, modelapi.ChatCompletions}
	all := []string{"qwen4", modelapi.Realtime, modelapi.Responses, modelapi.ChatCompletions}
	responses := []string{modelapi.Responses}
	sampled := []string{"qwen4", modelapi.Responses, modelapi.ChatCompletions}
	chat := []string{modelapi.ChatCompletions}
	localChat := []string{"qwen4", modelapi.ChatCompletions}
	*c = inferenceDefaults()
	c.API = "qwen4"
	var params []parameter
	add := func(apis []string, name string, dst any, usage string) {
		switch p := dst.(type) {
		case *string:
			fs.StringVar(p, name, *p, usage)
		case *int:
			fs.IntVar(p, name, *p, usage)
		case *map[realtime.Stage]json.RawMessage:
			// Parse the whole tool table at the schema boundary. The flag
			// package would otherwise echo a private JSON value on error.
			fs.String(name, "", usage)
		default:
			fs.Var(jsonOption{dst}, name, usage)
		}
		parts := strings.Split(name, "-")
		for i := 1; i < len(parts); i++ {
			parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
		}
		field := strings.Join(parts, "")
		typ := reflect.TypeOf(dst).Elem()
		group := "language"
		switch field {
		case "reasoningEffort", "reasoningMode":
			group = "reasoning"
		case "tools", "mode":
			group = "tools"
		default:
			for _, f := range reflect.VisibleFields(reflect.TypeOf(c.Sampling)) {
				if key, _, _ := strings.Cut(f.Tag.Get("json"), ","); key == field {
					group = "sampling"
					break
				}
			}
		}
		value := typ
		if typ.Kind() == reflect.Pointer {
			value = typ.Elem()
		}
		kind := map[reflect.Kind]string{reflect.Map: "object", reflect.String: "string", reflect.Float64: "number", reflect.Int: "integer", reflect.Uint64: "uint64"}[value.Kind()]
		params = append(params, parameter{Field: field, Flag: "--" + name, APIs: apis, Usage: usage, Group: group, Type: kind, destination: typ})
	}
	add(all, "api", &c.API, "qwen4 (default), openai-realtime, openai-responses, openai-chat-completions")
	add(all, "model", &c.Model, "required checkpoint directory (Qwen4) or remote model ID")
	add(all, "reasoning-effort", &c.ReasoningEffort, "Qwen4 off (default) or low, Realtime off for non-reasoning models or minimal/low/medium/high/xhigh, Responses none/minimal/low/medium/high/xhigh/max where supported, Chat Completions omit for provider default or set none/minimal/low/medium/high/xhigh")
	add(responses, "reasoning-mode", &c.ReasoningMode, "reasoning execution mode standard/pro where supported, omit for model default")
	add(responses, "verbosity", &c.Verbosity, "text verbosity low/medium/high, omit for model default")
	add(all, "max-output-tokens", &c.MaxOutputTokens, "per-request output budget including reasoning (default 1500, Realtime 1..4096)")
	add(sampled, "temperature", &c.Temperature, "sampling temperature (Qwen4 >=0, default 1, 0 greedy. Responses and Chat Completions 0..2, omitted by default)")
	add(sampled, "top-p", &c.TopP, "nucleus mass (Qwen4 >0..1, default 0.95. Responses and Chat Completions 0..1, omitted by default)")
	add(local, "top-k", &c.TopK, "candidate count 1..64 (default 20)")
	add(local, "min-p", &c.MinP, "probability threshold relative to the most likely token 0..1 (default 0)")
	add(localChat, "seed", &c.Seed, "Qwen4 uint64 (0 or omitted uses fresh randomness), Chat Completions 0..2^63-1 (omit for provider default)")
	add(local, "penalty-last-n", &c.PenaltyLastN, "penalty history length 0..4096 tokens (default 0 disables penalties)")
	add(localChat, "presence-penalty", &c.PresencePenalty, "presence penalty (Qwen4 defaults to 0, Chat Completions -2..2 when set)")
	add(localChat, "frequency-penalty", &c.FrequencyPenalty, "frequency penalty (Qwen4 defaults to 0, Chat Completions -2..2 when set)")
	add(local, "repetition-penalty", &c.RepetitionPenalty, "positive multiplier for repeated tokens (default 1)")
	add(localChat, "logit-bias", &c.LogitBias, "optional JSON map of model token IDs to -100..100")
	add(sampled, "top-logprobs", &c.TopLogprobs, "record numeric token log probabilities and up to 0..20 top alternatives (default disabled)")
	add(all, "width", &c.Width, "image width (default 960, multiple of 32 for Qwen4)")
	add(all, "height", &c.Height, "image height (default 544, multiple of 32 for Qwen4)")
	add(remote, "image-detail", &c.ImageDetail, "auto/low/high (default high), Responses also permits original where supported")
	add(responses, "image-context-compression", &c.ImageContextCompression, "auto/enabled/disabled, omit for model default")
	add(responses, "service-tier", &c.ServiceTier, "auto/default/flex/fast/priority/ultrafast, omit for project default")
	add(responses, "prompt-cache-mode", &c.PromptCacheMode, "implicit/explicit (this runner has no explicit breakpoints), omitted by default")
	add(responses, "prompt-cache-ttl", &c.PromptCacheTTL, "minimum implicit cache lifetime 30m/12h, omitted by default")
	add(responses, "prompt-cache-retention", &c.PromptCacheRetention, "legacy maximum retention in_memory/24h, omitted by default")
	add(all, "timeout-ms", &c.TimeoutMS, "per-request timeout in ms (remote default 90000, local inherits episode deadline)")
	add(remote, "endpoint", &c.Endpoint, "full wss or https URL without credentials or query, Chat Completions also permits HTTP on private IPs and loopback")
	add(remote, "api-key-env", &c.APIKeyEnv, "credential variable name (official default OPENAI_API_KEY, custom endpoints need a dedicated credential)")
	add(remote, "env-file", &c.EnvFile, "optional absolute private env file instead of the process environment")
	add(chat, "expected-response-model", &c.ExpectedResponseModel, "exact response model ID for a gateway that resolves the request alias differently")
	add(chat, "max-tokens-field", &c.MaxTokensField, "max_completion_tokens (default) or max_tokens")
	add(chat, "api-key-file", &c.APIKeyFile, "absolute path to a single-line provider key instead of apiKeyEnv and envFile")
	add(local, "strata-profile", &c.StrataProfile, "required absolute private Strata Metal profile")
	var names []string
	add(all, "mode", &c.Mode, "inference loop: staged (default) or direct (local stability, one act, optional local VLM)")
	for _, stage := range realtime.KnownTools() {
		names = append(names, string(stage))
	}
	add(all, "tools", &c.Tools, "JSON field patches by inference tool ("+strings.Join(names, ", ")+"). Each may select a profile file and override its fields")
	fs.Bool("replace-tools", false, "replace the file tools table instead of merging --tools")
	fs.String("unset", "", "comma-separated inherited request fields to return to provider defaults")
	return params
}

func listConfig(w io.Writer, params []parameter, api string) error {
	var out []parameter
	for _, p := range params {
		if api == "" || slices.Contains(p.APIs, api) {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return errors.New("unknown inference API")
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(out)
}
