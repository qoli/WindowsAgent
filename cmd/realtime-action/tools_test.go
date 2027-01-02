package main

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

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
	r, err := resolveTest(t, config, true, "--width", "1024", "--max-output-tokens", "320")
	if err != nil {
		t.Fatal(err)
	}
	plan := r.plan
	base := r.Fields["base"]
	ids := realtime.ToolIdentities(plan)
	if len(ids) != 4 || base["width"].Value != 1024 || base["maxOutputTokens"].Value != 320 || plan.Identity() != ids[realtime.Decide] {
		t.Fatal("base inheritance", ids)
	}
	s := ids[realtime.Stability]
	if s.API != "openai-realtime" || s.Width != 480 || s.Height != 272 || s.MaxOutputTokens != 125 || s.ReasoningEffort != "minimal" || s.TimeoutMS != 4321 {
		t.Fatal(s)
	}
	o := ids[realtime.Observe]
	if o.Model != base["model"].Value || o.Width != 1920 || o.Height != 1080 || o.Sampling != "temperature=0" || o.ReasoningEffort != "low" || o.MaxOutputTokens != 1800 {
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
	params := cli.flags(fs)
	r, err := resolveInference(fs, f, params, false, false)
	p := r.plan
	if err != nil {
		t.Fatal(err)
	}
	tools := realtime.ToolIdentities(p)
	a, b := tools[realtime.Stability], tools[realtime.Observe]
	if a.Model != "alias" || a.ExpectedResponseModel != "vendor/alias" || a.Width != 640 || a.Height != 256 || a.Sampling != `seed=0 logit_bias={"8":1}` || b.Model != "new" || b.ExpectedResponseModel != "" || b.Width != 640 || b.Height != 544 || b.MaxOutputTokens != 600 || b.Sampling != `seed=0 logit_bias={"3":2}` {
		t.Fatal(a, b)
	}
	write(other, `{"api":"openai-responses","model":"other","reasoningEffort":"low","tools":{"decide":{"profile":"default.json"}}}`)
	if _, err = resolveInference(fs, f, params, false, false); err == nil {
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

func TestRejectInvalidTools(t *testing.T) {
	const base = `{"api":"openai-chat-completions","model":"base","apiKeyEnv":"BASE_KEY","tools":`
	for _, v := range []string{
		`{}`, `null`, `{"locate":{}}`, `{"Observe":{"width":64}}`, `{"click":{"model":"x"}}`,
		`{"decide":{"maxOutputTokens":0}}`, `{"decide":{"api":null}}`, `{"decide":{"Width":800}}`,
		`{"observe":{"profile":"missing.json"}}`, `{"stability":{"height":24,"height":30}}`,
		`{"locate":{"apiKey":"secret-value"}}`, `{"decide":{"tools":{}}}`, `{"observe":null}`,
		`{"refine":{"topK":4}}`, `{"inspect":{"api":"openai-realtime","reasoningEffort":"low"}}`,
		`{"baseline":{"endpoint":"https://unrelated.example/v1"}}`,
		`{"proof":{"model":"x","api":"qwen4","reasoningEffort":"low"}}`,
	} {
		if _, err := resolveTest(t, base+v+"}", true); err == nil || strings.Contains(err.Error(), "secret-value") {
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
	for _, tc := range []struct {
		patch string
		w, h  int
	}{
		{"", 512, 288}, {`{"maxOutputTokens":128}`, 512, 288}, {`{"width":640}`, 640, 288}, {`{"width":960,"height":544}`, 960, 544},
	} {
		r := resolver{report: &resolution{}}
		root := layer{"api": {raw: json.RawMessage(`"qwen4"`), source: "default"}}
		var patch layer
		if tc.patch != "" {
			patch = layer{}
			var raw map[string]json.RawMessage
			if err := json.Unmarshal([]byte(tc.patch), &raw); err != nil {
				t.Fatal(err)
			}
			for k, v := range raw {
				patch[k] = setting{raw: v, source: "config.tools.stability." + k}
			}
		}
		fields, err := r.stage(realtime.Stability, root, patch, nil)
		if err != nil || string(fields["width"].raw) != strconv.Itoa(tc.w) || string(fields["height"].raw) != strconv.Itoa(tc.h) {
			t.Fatal(fields, err)
		}
	}
}

func TestReferencedGridDefaultsAreStageLocal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profile.json")
	if err := os.WriteFile(path, []byte(`{"api":"qwen4","model":"fixture"}`), 0600); err != nil {
		t.Fatal(err)
	}
	var cli inferenceConfig
	r := resolver{path: path, schema: make(schema), files: make(map[string]layer), report: &resolution{}}
	for _, p := range cli.flags(flag.NewFlagSet("grid", flag.ContinueOnError)) {
		r.schema[p.Field] = p
	}
	for _, stage := range []realtime.Stage{realtime.Stability, realtime.Observe} {
		fields, err := r.stage(stage, nil, layer{"profile": {raw: json.RawMessage(`"profile.json"`), source: "file"}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		c, err := fields.decode()
		w, h := 960, 544
		if stage == realtime.Stability {
			w, h = 512, 288
		}
		if err != nil || c.Width != w || c.Height != h {
			t.Fatal(stage, c.Width, c.Height, err)
		}
	}
}

func TestRetiredProfilesRejected(t *testing.T) {
	for _, name := range []string{"refine", "inspect", "baseline", "zoom", "proof"} {
		patch := `{"` + name + `":{"timeoutMs":9000}}`
		for _, full := range []bool{false, true} {
			for _, cli := range []bool{false, true} {
				doc := `{"api":"openai-chat-completions","model":"test"`
				var flags []string
				if cli {
					flags = []string{"--tools", patch}
				} else {
					doc += `,"tools":` + patch
				}
				if _, err := resolveTest(t, doc+"}", full, flags...); err == nil || !strings.Contains(err.Error(), "unknown inference tool") {
					t.Fatalf("stage=%s full=%t cli=%t: %v", name, full, cli, err)
				}
			}
		}
	}
}

func TestDisabledVLMDoesNotResolveProfile(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	var c inferenceConfig
	params := c.flags(fs)
	file := filepath.Join(t.TempDir(), "inference.json")
	if err := os.WriteFile(file, []byte(`{"api":"openai-responses","model":"fixture","reasoningEffort":"none","tools":{"locate":{"profile":"missing.json"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	r, e := resolveActive(fs, file, params, false, false, false)
	if e != nil {
		t.Fatal(e)
	}
	if got := realtime.ToolIdentities(r.plan); len(got) != 3 || got[realtime.Locate].Model != "" || r.Fields["tools.locate"] != nil {
		t.Fatal(got)
	}
	if _, e = resolveActive(fs, file, params, false, false, true); e == nil {
		t.Fatal("missing VLM profile ignored while enabled")
	}
}

func TestDirectModeConfiguration(t *testing.T) {
	const remote = `"api":"openai-responses","model":"remote-fixture","reasoningEffort":"medium"`
	for _, doc := range []string{
		`{"mode":null,` + remote + `}`, `{"mode":"typo",` + remote + `}`,
		`{"tools":{"act":{"mode":"direct"}},` + remote + `}`,
		`{"language":{"mode":"direct"},` + remote + `}`,
	} {
		if _, err := resolveTest(t, doc, false); err == nil {
			t.Fatal("invalid root mode accepted", doc)
		}
	}
	if _, err := resolveTest(t, `{"mode":"direct",`+remote+`}`, false); err == nil || !strings.Contains(err.Error(), "tools.stability") {
		t.Fatal(err)
	}
	doc := `{"mode":"direct",` + remote + `,"tools":{"act":{"profile":"does-not-exist.json"}}}`
	r, err := resolveTest(t, doc, false, "--mode", "staged")
	if err != nil || r.Mode != realtime.Staged || len(r.Active) != 4 || r.Fields["tools.act"] != nil {
		t.Fatal(err, r.Mode)
	}
	if _, err = resolveTest(t, doc, true, "--mode", "staged"); err == nil || !strings.Contains(err.Error(), "tools.act.profile") {
		t.Fatal(err)
	}
	r, err = resolveTest(t, `{`+remote+`,"tools":{"decide":{"profile":"does-not-exist.json"}}}`, false, "--mode", "direct", "--tools", `{"act":{"maxOutputTokens":5120}}`)
	if err == nil || !strings.Contains(err.Error(), "tools.stability") || strings.Contains(err.Error(), "tools.decide") ||
		r.Mode != realtime.Direct || r.Fields["tools.act"]["maxOutputTokens"].Value != 5120 || r.Fields["tools.observe"] != nil {
		t.Fatal(r.Mode, err)
	}
}

func TestDirectLocalStabilityAndOptionalLocate(t *testing.T) {
	model, profile := os.Getenv("QWEN4_TEST_MODEL"), os.Getenv("QWEN4_TEST_PROFILE")
	if model == "" || profile == "" {
		t.Skip("requires local checkpoint metadata and Strata profile")
	}
	const act = `{"api":"openai-responses","model":"test","reasoningEffort":"medium","width":1920,"height":1080,"maxOutputTokens":5120}`
	for _, vlm := range []bool{false, true} {
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		var c inferenceConfig
		params := c.flags(fs)
		if err := fs.Parse([]string{"--mode", "direct", "--model", model, "--strata-profile", profile, "--tools", `{"act":` + act + `}`}); err != nil {
			t.Fatal(err)
		}
		r, err := resolveActive(fs, "", params, false, false, vlm)
		if err != nil {
			t.Fatal(err)
		}
		ids := realtime.ToolIdentities(r.plan)
		a := ids[realtime.Act]
		if r.Mode != realtime.Direct || r.localOnly() || r.plan.Identity() != a || len(ids) != len(realtime.Direct.Stages(vlm)) || ids[realtime.Stability].API != "qwen4" || (ids[realtime.Locate].API == "qwen4") != vlm || a.Model != "test" || a.ReasoningEffort != "medium" || a.Width != 1920 || a.Height != 1080 || a.MaxOutputTokens != 5120 {
			t.Fatal(ids)
		}
	}
	if _, err := resolveTest(t, "", false, "--mode", "direct", "--model", model, "--strata-profile", profile, "--tools", `{"locate":`+act+`}`); err == nil || !strings.Contains(err.Error(), "tools.locate") {
		t.Fatal(err)
	}
}
