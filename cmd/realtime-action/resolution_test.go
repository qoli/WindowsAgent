package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/realtime"
)

func TestGroupedAndFlatAreEquivalent(t *testing.T) {
	const flat = `{"api":"openai-responses","model":"test","maxOutputTokens":5120,"temperature":0,"topP":0.8,"reasoningEffort":"low","reasoningMode":"standard","tools":{"decide":{"reasoningEffort":"high","temperature":1}}}`
	const grouped = `{"language":{"api":"openai-responses","model":"test","maxOutputTokens":5120},"sampling":{"temperature":0,"topP":0.8},"reasoning":{"effort":"low","mode":"standard"},"tools":{"decide":{"reasoning":{"effort":"high"},"sampling":{"temperature":1}}}}`
	base, err := parseProfile(t, flat)
	if err != nil {
		t.Fatal(err)
	}
	r, err := resolveTest(t, grouped, false)
	if err != nil {
		t.Fatal(err)
	}
	for stage, want := range realtime.ToolIdentities(base) {
		if realtime.ToolIdentities(r.plan)[stage] != want {
			t.Fatal(stage)
		}
	}
	got := r.Fields["tools.decide"]
	for key, src := range map[string]string{"api": "config.language.api", "temperature": "config.tools.decide.sampling.temperature", "reasoningEffort": "config.tools.decide.reasoning.effort", "topP": "config.sampling.topP", "width": "default", "timeoutMs": "provider"} {
		if got[key].Source != src {
			t.Error(key, got[key])
		}
	}
	for _, bad := range []string{
		`"sampling":{"temperature":0},"temperature":1`, `"reasoning":{"effort":"low","reasoningEffort":"high"}`,
		`"sampling":{"width":960}`, `"language":{"reasoningEffort":"low"}`, `"sampling":{"topP":null}`,
		`"vision":{"model":"wrong"}`, `"reasoning":{}`, `"sampling":{"topK":"bad"}`,
	} {
		if _, err := parseProfile(t, `{"api":"openai-chat-completions","model":"test",`+bad+`}`); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}

func TestToolsPatchReplacesOnlySelectedFields(t *testing.T) {
	const doc = `{"api":"openai-chat-completions","model":"test","temperature":1,"tools":{
	"observe":{"reasoningEffort":"low","maxOutputTokens":5120},
	"decide":{"reasoningEffort":"low","maxOutputTokens":5120},
	"locate":{"width":1312,"height":768,"maxOutputTokens":4096,"timeoutMs":90000}}}`
	const patch = `{"locate":{"width":1024,"sampling":{"temperature":0}}}`
	r, err := resolveTest(t, doc, false, "--tools", patch)
	if err != nil {
		t.Fatal(err)
	}
	ids := realtime.ToolIdentities(r.plan)
	for _, s := range []realtime.Stage{realtime.Observe, realtime.Decide} {
		if ids[s].ReasoningEffort != "low" || ids[s].MaxOutputTokens != 5120 {
			t.Fatal(s, ids[s])
		}
	}
	l := ids[realtime.Locate]
	if l.Width != 1024 || l.Height != 768 || l.MaxOutputTokens != 4096 || l.Sampling != "temperature=0" || r.Fields["tools.locate"]["width"].Source != "cli.tools.locate.width" {
		t.Fatal(l)
	}
	reset, err := parseProfile(t, doc, "--tools", patch, "--replace-tools")
	if err != nil || realtime.ToolIdentities(reset)[realtime.Observe].MaxOutputTokens != 1500 || realtime.ToolIdentities(reset)[realtime.Locate].Height != 544 {
		t.Fatal(err)
	}
}

func TestExplicitResetAndZero(t *testing.T) {
	const doc = `{"api":"openai-chat-completions","model":"test","seed":5,"topP":0.7,"temperature":0.8,"reasoningEffort":"low","tools":{"observe":{"temperature":null,"reasoning":{"effort":null},"seed":0}}}`
	r, err := resolveTest(t, doc, false, "--unset", "topP")
	if err != nil {
		t.Fatal(err)
	}
	ids := realtime.ToolIdentities(r.plan)
	if ids[realtime.Observe].Sampling != "seed=0" || ids[realtime.Observe].ReasoningEffort != "" || ids[realtime.Decide].Sampling != "temperature=0.8 seed=5" {
		t.Fatal(ids)
	}
	fields := r.Fields["tools.observe"]
	if fields["temperature"].ResetBy != "config.tools.observe.temperature" || fields["topP"].ResetBy != "cli.unset" {
		t.Fatal(fields)
	}
	for _, args := range [][]string{{"--unset", "model"}, {"--unset", "endpoint"}, {"--unset", "bogus"}, {"--unset", "seed", "--seed", "0"}} {
		if _, err := parseProfile(t, doc, args...); err == nil {
			t.Fatal(args)
		}
	}
}

func TestCommandAndToolBindingRules(t *testing.T) {
	const api = `{"api":"openai-responses","model":"test","temperature":0.5,"reasoningEffort":"low","width":1280}`
	cli, err := parseProfile(t, api, "--api", "openai-realtime", "--model", "gpt-realtime-2.1", "--reasoning-effort", "low")
	if err != nil {
		t.Fatal(err)
	}
	patch, err := parseProfile(t, api, "--tools", `{"observe":{"language":{"api":"openai-realtime","model":"gpt-realtime-2.1"},"reasoning":{"effort":"low"}}}`)
	if err != nil || cli.Identity() != realtime.ToolIdentities(patch)[realtime.Observe] {
		t.Fatal(err)
	}
	const alias = `{"api":"openai-chat-completions","model":"old","expectedResponseModel":"old-resolved","apiKeyEnv":"FIXTURE_PRIVATE"}`
	for _, args := range [][]string{{"--model", "new"}, {"--tools", `{"decide":{"model":"new"}}`}} {
		p, err := parseProfile(t, alias, args...)
		if err != nil || p.Identity().ExpectedResponseModel != "" {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"--endpoint", "https://other.invalid/v1"}, {"--tools", `{"decide":{"endpoint":"https://other.invalid/v1"}}`}} {
		if _, err := parseProfile(t, alias, args...); err == nil || !strings.Contains(err.Error(), "own explicit") {
			t.Fatal(err)
		}
	}
	r, err := resolveTest(t, alias, false, "--endpoint", "https://other.invalid/v1", "--api-key-file", "/not-a-real-file")
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := r.Fields["tools.observe"]["apiKeyEnv"]; exists {
		t.Fatal("retained old credential source")
	}
	if r.plan.Identity().ExpectedResponseModel != "" {
		t.Fatal("retained old alias")
	}
}

func TestToolProfilesAndBaseValidation(t *testing.T) {
	const base = `{"api":"openai-chat-completions","model":"test","tools":`
	for _, stage := range realtime.InferenceTools() {
		doc := base + `{"` + string(stage) + `":{"profile":"absent.json"}}}`
		_, err := resolveTest(t, doc, false)
		if err == nil || !strings.Contains(err.Error(), "tools."+string(stage)) {
			t.Fatal(stage, err)
		}
		if _, err = resolveTest(t, doc, true); err == nil {
			t.Fatal("not checked", stage)
		}
	}
	all := map[string]any{}
	for _, stage := range realtime.InferenceTools() {
		all[string(stage)] = map[string]string{"api": "openai-chat-completions", "model": "tool"}
	}
	data, _ := json.Marshal(all)
	for _, start := range []string{`{"tools":`, `{"api":"qwen4","model":"/absent","tools":`} {
		doc := start + string(data) + "}"
		r, err := resolveTest(t, doc, false)
		if err != nil || r.plan.Identity().Model != "tool" || r.localOnly() {
			t.Fatal(err)
		}
		_, err = resolveTest(t, doc, true)
		if (err != nil) != strings.Contains(start, "absent") {
			t.Fatal(err)
		}
	}
}

func TestDiagnosticRedactionAndOrigin(t *testing.T) {
	const doc = `{"api":"openai-chat-completions","model":"test","endpoint":"https://private-name.invalid/chat","apiKeyEnv":"PRIVATE_VARIABLE","envFile":"/PRIVATE_PATH","tools":{"observe":{"profile":"PRIVATE_FILE"}}}`
	for _, full := range []bool{true, false} {
		r, err := resolveTest(t, doc, full)
		b, _ := json.Marshal(r)
		if err == nil {
			t.Fatal(err)
		}
		if err != nil {
			b = append(b, err.Error()...)
		}
		for _, private := range []string{"private-name", "PRIVATE_VARIABLE", "PRIVATE_PATH", "PRIVATE_FILE"} {
			if strings.Contains(string(b), private) {
				t.Fatal("private configuration leaked")
			}
		}
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "other.json")
	if err := os.WriteFile(file, []byte(`{"api":"openai-chat-completions","model":"alt","temperature":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	ref, _ := json.Marshal(map[string]any{"observe": map[string]string{"profile": file}})
	r, err := resolveTest(t, doc, false, "--tools", string(ref))
	if err != nil || r.Fields["tools.observe"]["temperature"].Source != "cli.tools.observe.profile.temperature" {
		t.Fatal(err)
	}
}

func TestInheritedToolCredentialsStayAtTheirDestination(t *testing.T) {
	const doc = `{"api":"openai-chat-completions","model":"base","tools":{
		"observe":{"apiKeyEnv":"OLD_ENV","expectedResponseModel":"old","width":832},
		"locate":{"api":"openai-chat-completions","endpoint":"https://fixed.invalid/chat","model":"pinned","apiKeyEnv":"FIXED","expectedResponseModel":"fixed"}
	}}`
	r, err := resolveTest(t, doc, false, "--endpoint", "https://new.invalid/chat", "--api-key-file", "/fixture")
	if err != nil {
		t.Fatal(err)
	}
	o := r.Fields["tools.observe"]
	if o["apiKeyEnv"].Source != "" || o["apiKeyFile"].Source != "cli.apiKeyFile" || o["expectedResponseModel"].Source != "" {
		t.Fatal(o)
	}
	l := r.Fields["tools.locate"]
	if l["apiKeyEnv"].Source != "config.tools.locate.apiKeyEnv" || l["expectedResponseModel"].Source != "config.tools.locate.expectedResponseModel" {
		t.Fatal(l)
	}
	r, err = resolveTest(t, doc, false, "--model", "new")
	if err != nil || r.Fields["tools.observe"]["expectedResponseModel"].Source != "" || r.Fields["tools.observe"]["apiKeyEnv"].Source == "" {
		t.Fatal(err)
	}
	r, err = resolveTest(t, doc, false, "--api", "openai-responses", "--model", "new", "--reasoning-effort", "low")
	if err != nil || r.Fields["tools.observe"]["apiKeyEnv"].Source != "" || r.Fields["tools.observe"]["width"].Value != 832 {
		t.Fatal(err)
	}
}

func TestFullCheckIncludesSupersededFileSettings(t *testing.T) {
	const doc = `{"api":"openai-chat-completions","model":"base","timeoutMs":0,"tools":{"locate":{"profile":"missing.json"}}}`
	args := []string{"--timeout-ms", "5000", "--replace-tools"}
	if _, err := resolveTest(t, doc, false, args...); err != nil {
		t.Fatal(err)
	}
	_, err := resolveTest(t, doc, true, args...)
	if err == nil || !strings.Contains(err.Error(), "config.timeoutMs") || !strings.Contains(err.Error(), "config.tools.locate.profile") {
		t.Fatal(err)
	}
}

func TestProviderFailureIncludesSource(t *testing.T) {
	const doc = `{"api":"openai-chat-completions","model":"example","tools":{"observe":{"sampling":{"topK":12}}}}`
	_, err := resolveTest(t, doc, false)
	if err == nil || !strings.Contains(err.Error(), "config.tools.observe.sampling.topK unsupported by openai-chat-completions") {
		t.Fatal(err)
	}
	const remote = `{"api":"openai-chat-completions","model":"example","tools":{"observe":{"vision":"/old"}}}`
	if _, err = resolveTest(t, remote, false); err == nil || !strings.Contains(err.Error(), "config.tools.observe.vision") {
		t.Fatal(err)
	}
}

func TestCLIPrivatePatchAndExactNumbers(t *testing.T) {
	const base = `{"model":"chat","sampling":{"temperature":0.5}}`
	r, err := resolveTest(t, base, false, "--api", "openai-chat-completions")
	if err != nil || r.plan.Identity().Sampling != "temperature=0.5" {
		t.Fatal(err)
	}
	for _, v := range []string{`{"observe":{"apiKeyFile":"/PRIVATE_FIXTURE",}}`, `{"observe":{"apiKeyEnv":"PRIVATE_FIXTURE","apiKeyEnv":"DUPLICATE"}}`} {
		_, err = resolveTest(t, base, false, "--tools", v)
		if err == nil || !strings.Contains(err.Error(), "cli.tools") || strings.Contains(err.Error(), "PRIVATE_FIXTURE") {
			t.Fatal(err)
		}
	}
	r, err = resolveTest(t, "", false, "--model", "fixture", "--tools", `{"decide":{"sampling":{"seed":18446744073709551615}},"stability":{"width":null}}`)
	// Inspecting a nonexistent checkpoint must fail after parsing the seed.
	if err == nil || !strings.Contains(r.Rejected["tools.decide"], "metadata") {
		t.Fatal(err)
	}
	got, _ := json.Marshal(r.Fields["tools.decide"]["seed"].Value)
	if string(got) != "18446744073709551615" || r.Fields["tools.stability"]["width"].ResetBy != "cli.tools.stability.width" {
		t.Fatal(string(got), r.Fields["tools.stability"]["width"])
	}
}

func TestFullCheckValidatesReferencedFileBeforeToolOverrides(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "provider.json")
	if err := os.WriteFile(profile, []byte(`{"api":"openai-chat-completions","model":"chat","temperature":4}`), 0600); err != nil {
		t.Fatal(err)
	}
	patch, _ := json.Marshal(map[string]any{"decide": map[string]any{"profile": profile, "temperature": 0}})
	const base = `{"api":"openai-chat-completions","model":"base"}`
	if _, err := resolveTest(t, base, false, "--tools", string(patch)); err != nil {
		t.Fatal(err)
	}
	r, err := resolveTest(t, base, true, "--tools", string(patch))
	if err == nil || !strings.Contains(r.Rejected["tools.decide"], "cli.tools.decide.profile") || strings.Contains(err.Error(), profile) {
		t.Fatal(err)
	}
}
