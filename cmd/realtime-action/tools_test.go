package main

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/qwen4"
	"github.com/qoli/WindowsAgent/internal/realtime"
)

func TestPerToolConfig(t *testing.T) {
	const config = `{
		"api":"openai-responses","model":"vision-default","reasoningEffort":"none",
		"width":960,"height":544,"maxOutputTokens":300,"timeoutMs":4321,
		"tools":{
			"stability":{"api":"openai-realtime","model":"gpt-realtime-2.1","reasoningEffort":"minimal","width":480,"height":272,"maxOutputTokens":125},
			"observe":{"width":1920,"height":1080,"reasoningEffort":"low","temperature":0,"maxOutputTokens":1800},
			"decide":{"model":"other","reasoningEffort":"high","maxOutputTokens":2048},
			"locate":{"api":"openai-chat-completions","model":"vendor/ui","endpoint":"https://gateway.example/chat","apiKeyEnv":"TEST_GATEWAY","expectedResponseModel":"ui","maxTokensField":"max_tokens","topP":0.9}
		}
	}`
	plan, err := parseProfile(t, config, "--width", "1024", "--max-output-tokens", "320")
	if err != nil {
		t.Fatal(err)
	}
	base := plan.Identity()
	ids := realtime.ToolIdentities(plan)
	if len(ids) != 4 || base.Width != 1024 || base.MaxOutputTokens != 320 {
		t.Fatal("base inheritance", ids)
	}
	s := ids[realtime.Stability]
	if s.API != "openai-realtime" || s.Width != 480 || s.Height != 272 || s.MaxOutputTokens != 125 || s.ReasoningEffort != "minimal" || s.TimeoutMS != 4321 {
		t.Fatal(s)
	}
	o := ids[realtime.Observe]
	if o.Model != base.Model || o.Width != 1920 || o.Height != 1080 || o.Sampling != "temperature=0" || o.ReasoningEffort != "low" || o.MaxOutputTokens != 1800 {
		t.Fatal(o)
	}
	d := ids[realtime.Decide]
	if d.Model != "other" || d.Width != 1024 || d.Height != 544 || d.MaxOutputTokens != 2048 || d.ReasoningEffort != "high" {
		t.Fatal(d)
	}
	l := ids[realtime.Locate]
	if l.ReasoningEffort != "" || l.MaxTokensField != "max_tokens" || l.ExpectedResponseModel != "ui" || l.Sampling != "top_p=0.9" || l.MaxOutputTokens != 320 {
		t.Fatal(l)
	}
	b, _ := json.Marshal(ids)
	if strings.Contains(string(b), "gateway.example") || strings.Contains(string(b), "TEST_GATEWAY") {
		t.Fatal("private tool settings exposed")
	}
	delete(ids, realtime.Decide)
	if realtime.ToolIdentities(plan)[realtime.Decide] != d {
		t.Fatal("could mutate stage plan")
	}
}

func TestToolProfileReferenceAndCLI(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "default.json")
	other := filepath.Join(dir, "other.json")
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(f, `{"api":"openai-responses","model":"base","reasoningEffort":"low","width":1200,"tools":{"stability":{"profile":"other.json","height":256},"observe":{"profile":"other.json","model":"new","logitBias":{"3":2}}}}`)
	write(other, `{"api":"openai-chat-completions","model":"alias","expectedResponseModel":"vendor/alias","apiKeyEnv":"TEST_KEY","maxOutputTokens":600,"width":640,"logitBias":{"8":1},"seed":0}`)
	fs := flag.NewFlagSet("tools", flag.ContinueOnError)
	var cli inferenceConfig
	cli.flags(fs)
	p, err := resolveInference(fs, f, cli, false)
	if err != nil {
		t.Fatal(err)
	}
	tools := realtime.ToolIdentities(p)
	a, b := tools[realtime.Stability], tools[realtime.Observe]
	if a.Model != "alias" || a.ExpectedResponseModel != "vendor/alias" || a.Width != 640 || a.Height != 256 || a.Sampling != `seed=0 logit_bias={"8":1}` || b.Model != "new" || b.ExpectedResponseModel != "" || b.Width != 640 || b.Height != 544 || b.MaxOutputTokens != 600 || b.Sampling != `seed=0 logit_bias={"3":2}` {
		t.Fatal(a, b)
	}
	write(other, `{"api":"openai-responses","model":"other","reasoningEffort":"low","tools":{"decide":{"profile":"default.json"}}}`)
	if _, err = resolveInference(fs, f, cli, false); err == nil {
		t.Fatal("recursive reference accepted")
	}
	if realtime.ToolIdentities(p)[realtime.Observe] != b {
		t.Fatal("profile changed after inspection")
	}
	p, err = parseProfile(t, "", "--api", "openai-responses", "--model", "example", "--reasoning-effort", "low", "--tools", `{"locate":{"height":864,"maxOutputTokens":55}}`)
	if err != nil || realtime.ToolIdentities(p)[realtime.Locate].Height != 864 {
		t.Fatal(err)
	}
}

func TestRetiredProfilesRejected(t *testing.T) {
	for _, name := range []string{"refine", "inspect", "baseline", "zoom", "proof"} {
		patch := `{"` + name + `":{"timeoutMs":9000}}`
		const base = `{"api":"openai-chat-completions","model":"test"`
		if _, err := parseProfile(t, base+`,"tools":`+patch+"}"); err == nil {
			t.Fatal("accepted retired profile", name)
		}
		if _, err := parseProfile(t, base+"}", "--tools", patch); err == nil {
			t.Fatal("accepted retired CLI override", name)
		}
	}
}

func TestRejectInvalidTools(t *testing.T) {
	const base = `{"api":"openai-chat-completions","model":"base","apiKeyEnv":"BASE_KEY","tools":`
	for _, v := range []string{
		`{}`, `null`, `{"locate":{}}`, `{"Observe":{"width":64}}`, `{"click":{"model":"x"}}`,
		`{"decide":{"maxOutputTokens":0}}`, `{"decide":{"width":null}}`, `{"decide":{"Width":800}}`,
		`{"observe":{"profile":"missing.json"}}`, `{"stability":{"height":24,"height":30}}`,
		`{"locate":{"apiKey":"secret-value"}}`, `{"decide":{"tools":{}}}`, `{"observe":null}`,
		`{"refine":{"topK":4}}`, `{"inspect":{"api":"openai-realtime","reasoningEffort":"low"}}`,
		`{"baseline":{"endpoint":"https://unrelated.example/v1"}}`,
		`{"proof":{"model":"x","api":"qwen4","reasoningEffort":"low"}}`,
	} {
		if _, err := parseProfile(t, base+v+"}"); err == nil || strings.Contains(err.Error(), "secret-value") {
			t.Errorf("invalid tool settings: %s (%v)", v, err)
		}
	}
	if _, err := parseProfile(t, base+`{"locate":{"width":-1}}}`); err == nil || !strings.Contains(err.Error(), "tools.locate") {
		t.Fatal(err)
	}
}

func TestPerToolLocalReasoning(t *testing.T) {
	model, profile := os.Getenv("QWEN4_TEST_MODEL"), os.Getenv("QWEN4_TEST_PROFILE")
	if model == "" || profile == "" {
		t.Skip("requires local checkpoint metadata and Strata profile")
	}
	const tools = `{"observe":{"reasoningEffort":"low","maxOutputTokens":5120},"decide":{"reasoningEffort":"low","maxOutputTokens":5120},"locate":{"reasoningEffort":"off","maxOutputTokens":4096}}`
	p, err := parseProfile(t, "", "--model", model, "--strata-profile", profile, "--tools", tools)
	if err != nil {
		t.Fatal(err)
	}
	ids := realtime.ToolIdentities(p)
	for _, stage := range realtime.InferenceTools() {
		effort, limit := "off", realtime.MaxTokens
		switch stage {
		case realtime.Observe, realtime.Decide:
			effort, limit = "low", 5120
		case realtime.Locate:
			limit = 4096
		}
		id := ids[stage]
		if id.API != "qwen4" || id.ReasoningEffort != effort || id.MaxOutputTokens != limit {
			t.Errorf("%s: effort=%s limit=%d", stage, id.ReasoningEffort, id.MaxOutputTokens)
		}
	}
}

func TestLocalStabilityDefaults(t *testing.T) {
	var base inferenceConfig
	base.flags(flag.NewFlagSet("local", flag.ContinueOnError))
	base.Model = "fixture"
	for _, tc := range []struct {
		raw  string
		w, h int
	}{
		{"", 512, 288},
		{`{"maxOutputTokens":128}`, 512, 288},
		{`{"width":640}`, 640, 288},
		{`{"width":960,"height":544}`, 960, 544},
	} {
		var patch json.RawMessage
		if tc.raw != "" {
			patch = json.RawMessage(tc.raw)
		}
		c, err := stageConfig(realtime.Stability, base, patch, "", nil)
		if err != nil || c.Width != tc.w || c.Height != tc.h {
			t.Fatalf("%s: %d × %d, %v", tc.raw, c.Width, c.Height, err)
		}
	}
	for _, stage := range realtime.InferenceTools() {
		if stage == realtime.Stability {
			continue
		}
		c, err := stageConfig(stage, base, json.RawMessage(`{"maxOutputTokens":128}`), "", nil)
		if err != nil || c.Width != 960 || c.Height != 544 {
			t.Fatal(stage, c.Width, c.Height, err)
		}
	}
}

func TestDefaultReuseRequiresOnlyLocalTools(t *testing.T) {
	tools := map[realtime.Stage]qwen4.Identity{realtime.Stability: {API: "qwen4"}}
	if !localOnly("qwen4", tools) || localOnly("openai-responses", nil) {
		t.Fatal("wrong default reuse")
	}
	tools[realtime.Locate] = qwen4.Identity{API: "openai-responses"}
	if localOnly("qwen4", tools) {
		t.Fatal("mixed plans cannot reuse images")
	}
}

func TestReferencedGridDefaultsAreStageLocal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profile.json")
	if err := os.WriteFile(path, []byte(`{"api":"qwen4","model":"fixture"}`), 0600); err != nil {
		t.Fatal(err)
	}
	files := map[string]inferenceConfig{}
	for _, stage := range []realtime.Stage{realtime.Stability, realtime.Observe} {
		c, err := stageConfig(stage, inferenceConfig{}, json.RawMessage(`{"profile":"profile.json"}`), path, files)
		w, h := 960, 544
		if stage == realtime.Stability {
			w, h = 512, 288
		}
		if err != nil || c.Width != w || c.Height != h {
			t.Fatal(stage, c.Width, c.Height, err)
		}
	}
}
