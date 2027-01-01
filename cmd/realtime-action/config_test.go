package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/realtime"
)

func TestCatalogueCoversEveryProfileField(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	var c inferenceConfig
	params := c.flags(fs)
	names := make(map[string]bool)
	for _, param := range params {
		if names[param.Field] || param.Usage == "" || len(param.APIs) == 0 {
			t.Fatal(param)
		}
		names[param.Field] = true
	}
	for _, f := range reflect.VisibleFields(reflect.TypeOf(c)) {
		if f.Anonymous {
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if !names[name] {
			t.Fatal("field missing from --list-config", name)
		}
		delete(names, name)
	}
	if len(names) != 0 {
		t.Fatal(names)
	}
	for _, api := range []string{"qwen4", "openai-responses", "openai-realtime", "openai-chat-completions"} {
		var b bytes.Buffer
		var got []parameter
		if listConfig(&b, params, api) != nil || json.Unmarshal(b.Bytes(), &got) != nil || len(got) == 0 {
			t.Fatal(api)
		}
		for _, p := range got {
			if !slices.Contains(p.APIs, api) || api == "openai-realtime" && p.Field == "temperature" {
				t.Fatal(p)
			}
		}
	}
}

func TestProfileSamplingOverrides(t *testing.T) {
	const base = `"api":"openai-responses","model":"gpt-5.4","reasoningEffort":"none"`
	p, err := parseProfile(t, "{"+base+`,"temperature":0.8,"topP":0.85,"topLogprobs":1,"verbosity":"medium"}`,
		"--temperature", "0", "--top-logprobs", "0", "--verbosity", "low")
	if err != nil {
		t.Fatal(err)
	}
	if id := p.Identity(); id.Sampling != "temperature=0 top_p=0.85 top_logprobs=0" || id.Verbosity != "low" {
		t.Fatal(id)
	}
	for _, extra := range []string{`"temperature":null`, `"topP":2`, `"topK":1`, `"seed":0`, `"minP":0`, `"topLogprobs":21`, `"logitBias":{"1":null}`} {
		if _, err := parseProfile(t, "{"+base+","+extra+"}"); err == nil {
			t.Fatal(extra)
		}
	}
	var c inferenceConfig
	fs := flag.NewFlagSet("sampling", flag.ContinueOnError)
	c.flags(fs)
	if err := fs.Parse([]string{"--seed", "18446744073709551615", "--top-k", "7", "--logit-bias", `{"5":2}`}); err != nil {
		t.Fatal(err)
	}
	if *c.Seed != ^uint64(0) || *c.TopK != 7 || c.LogitBias[5] != 2 {
		t.Fatal("local options")
	}
	for _, bad := range []string{`{"01":0}`, `{"0":null}`, `{"5":2,"5":1}`, `null`, `{}`} {
		if fs.Set("logit-bias", bad) == nil {
			t.Fatal(bad)
		}
	}
}

func parseProfile(t *testing.T, doc string, args ...string) (realtime.InferencePlan, error) {
	t.Helper()
	r, err := resolveTest(t, doc, false, args...)
	return r.plan, err
}

func resolveTest(t *testing.T, doc string, full bool, args ...string) (*resolution, error) {
	t.Helper()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	var c inferenceConfig
	params := c.flags(fs)
	reuse := fs.Bool("reuse-identical", false, "")
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	var path string
	if doc != "" {
		path = filepath.Join(t.TempDir(), "profile.json")
		if err := os.WriteFile(path, []byte(doc), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return resolveInference(fs, path, params, *reuse, full)
}

func TestInferenceOverrideAndCredentialIsolation(t *testing.T) {
	const doc = `{"api":"openai-realtime","model":"gpt-realtime-2.1","reasoningEffort":"medium","imageDetail":"low","timeoutMs":1234,"maxOutputTokens":77,"width":800,"apiKeyEnv":"FAKE_PRIVATE_LABEL"}`
	t.Setenv("FAKE_PRIVATE_LABEL", "")
	p, err := parseProfile(t, doc, "--reasoning-effort", "high", "--width", "1280", "--model", "gpt-realtime-2.1-mini")
	if err != nil {
		t.Fatal(err)
	}
	id := p.Identity()
	if id.API != "openai-realtime" || id.Model != "gpt-realtime-2.1-mini" || id.ReasoningEffort != "high" || id.TimeoutMS != 1234 || id.Width != 1280 || id.Height != 544 || id.ImageDetail != "low" || realtime.OutputLimit(p) != 77 {
		t.Fatal(id)
	}
	b, _ := json.Marshal(id)
	if strings.Contains(string(b), "FAKE_PRIVATE_LABEL") {
		t.Fatal("credential configuration in metadata")
	}
	p, err = parseProfile(t, "", "--api", "openai-responses", "--model", "gpt-5.4", "--reasoning-effort", "none")
	if err != nil || p.Identity().Width != 960 || realtime.OutputLimit(p) != 1500 {
		t.Fatal(err)
	}
}

func TestRejectAmbiguousProfiles(t *testing.T) {
	const base = `"api":"openai-realtime","model":"gpt-realtime-2.1","reasoningEffort":"medium"`
	for _, extra := range []string{`"reasoningEffort":"low"`, `"API":"openai-realtime"`, `"width":null`, `"maxOutputTokens":0`, `"apiKey":"private-fixture"`, `"enableInput":true`, `"model":"gpt-realtime-1.5"`, `"timeoutMs":-1`, `"typo":true`} {
		if _, err := parseProfile(t, "{"+base+","+extra+"}"); err == nil || strings.Contains(err.Error(), "private-fixture") {
			t.Fatal("unsafe config", extra)
		}
	}
	for _, args := range [][]string{{"--strata-profile", "bad"}, {"--reuse-identical"}, {"--api", "qwen4"}, {"--api", "other"}, {"--reasoning-effort", "off"}} {
		if _, err := parseProfile(t, "{"+base+"}", args...); err == nil {
			t.Fatal(args)
		}
	}
	if _, err := parseProfile(t, "", "--reasoning-effort", "low"); err == nil || !strings.Contains(err.Error(), "model is required") {
		t.Fatal(err)
	}
	if _, err := parseProfile(t, "", "--model", "fixture", "--reasoning-effort", "unknown"); err == nil || !strings.Contains(err.Error(), "off or low") {
		t.Fatal(err)
	}
}

func TestRetiredVisionOptions(t *testing.T) {
	for _, field := range []string{`"customVision":true`, `"vision":"relative"`, `"vision":{}`, `"vision":null`} {
		if _, err := parseProfile(t, `{"api":"qwen4","model":"/missing",`+field+"}"); err == nil || !strings.Contains(err.Error(), "vision") {
			t.Fatal(field, err)
		}
	}
	r, err := resolveTest(t, `{"api":"qwen4","model":"/missing","customVision":false,"vision":"/old"}`, false)
	if err == nil || !strings.Contains(err.Error(), "config.json metadata") || len(r.Warnings) != 2 {
		t.Fatal("migration must retain model validation", err, r.Warnings)
	}
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	var c inferenceConfig
	c.flags(fs)
	if fs.Lookup("custom-vision") != nil || fs.Lookup("vision") != nil {
		t.Fatal("retired launcher option registered")
	}
}

func TestVisionProfilePreflight(t *testing.T) {
	model, profile := os.Getenv("QWEN4_TEST_MODEL"), os.Getenv("QWEN4_TEST_PROFILE")
	if os.Getenv("QWEN4_STRATA_VISION_ACCEPTANCE") != "1" || model == "" || profile == "" {
		t.Skip("requires local Strata vision profile")
	}
	doc, err := json.Marshal(map[string]string{"api": "qwen4", "model": model, "strataProfile": profile})
	if err != nil {
		t.Fatal(err)
	}
	p, err := parseProfile(t, string(doc))
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Identity().Vision; got != "Strata Vision GPU (own)" {
		t.Fatal(got)
	}
}

func TestChatStyleSelectedByConfig(t *testing.T) {
	const doc = `{"api":"openai-chat-completions","endpoint":"http://127.0.0.1:8080/custom","apiKeyEnv":"CUSTOM_API_KEY","model":"org/vision","expectedResponseModel":"vision-1","maxTokensField":"max_tokens","temperature":0.2}`
	p, err := parseProfile(t, doc, "--temperature", "0", "--top-p", "0.7")
	if err != nil {
		t.Fatal(err)
	}
	id := p.Identity()
	if id.API != "openai-chat-completions" || id.Model != "org/vision" || id.ExpectedResponseModel != "vision-1" ||
		id.MaxTokensField != "max_tokens" || id.Sampling != "temperature=0 top_p=0.7" || id.ReasoningEffort != "" || realtime.OutputLimit(p) != 1500 {
		t.Fatal(id)
	}
	for _, arg := range [][]string{{"--api", "openai-responses"}, {"--api", "qwen4"}, {"--top-k", "3"}, {"--max-tokens-field", "invalid"}, {"--verbosity", "low"}, {"--api-key-file", "invalid"}} {
		if _, err := parseProfile(t, doc, arg...); err == nil {
			t.Fatal("accepted", arg)
		}
	}
	if _, err := parseProfile(t, `{"api":"qwen4","model":"fixture","maxTokensField":"max_tokens"}`); err == nil || !strings.Contains(err.Error(), "remote options") {
		t.Fatal(err)
	}
}
