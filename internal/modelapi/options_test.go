package modelapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/qwen4"
)

func TestResponseOptionsOnWire(t *testing.T) {
	g := localGenerator(t, Responses, func(w http.ResponseWriter, r *http.Request) {
		var got map[string]any
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
			return
		}
		delete(got, "input")
		b, _ := json.Marshal(got)
		const want = `{"image":{"context_compression":"disabled"},"include":["message.output_text.logprobs"],"max_output_tokens":125,"model":"gpt-5.4","prompt_cache_options":{"mode":"implicit","ttl":"30m"},"reasoning":{"effort":"none","mode":"standard"},"service_tier":"default","store":false,"temperature":0,"text":{"verbosity":"low"},"top_logprobs":1,"top_p":0.9}`
		if string(b) != want {
			t.Errorf("unexpected request %s", b)
		}
		fmt.Fprint(w, `{"model":"gpt-5.4","service_tier":"default","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"READY","logprobs":[{"token":"READY","logprob":-0.1,"top_logprobs":[{"token":"private alternative","logprob":-0.01}]}]}]}],"usage":{"input_tokens":12,"output_tokens":1}}`)
	})
	c := g.config
	if err := json.Unmarshal([]byte(`{"temperature":0,"topP":0.9,"topLogprobs":1,"serviceTier":"default","verbosity":"low","reasoningMode":"standard","imageContextCompression":"disabled","promptCacheMode":"implicit","promptCacheTtl":"30m"}`), &c); err != nil {
		t.Fatal(err)
	}
	p, err := Inspect(c)
	if err != nil {
		t.Fatal(err)
	}
	*c.Temperature = 1
	g.config = p.config
	result, err := g.Generate(context.Background(), tinyInput())
	b, _ := json.Marshal(result)
	if err != nil || result.Text != "READY" || result.ServiceTier != "default" || result.Logprobs == nil || len(result.Logprobs.Scores) != 1 || result.Logprobs.Scores[0].Logprob != -0.1 || result.Logprobs.Scores[0].Top[0] != -0.01 || strings.Contains(string(b), "private alternative") {
		t.Fatal(err, string(b))
	}
	if _, err := g.config.scores(nil); err == nil {
		t.Fatal("missing requested scores")
	}
}

func TestSamplingCapabilities(t *testing.T) {
	for _, api := range []string{Realtime, Responses} {
		cfg := fixture(api)
		raw, err := cfg.payload(context.Background(), tinyInput())
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"temperature", "top_p", "logprobs", "verbosity", "service_tier", "prompt_cache", "context_compression"} {
			if strings.Contains(string(raw), key) {
				t.Fatal("injected default", key)
			}
		}
		for _, doc := range []string{
			`{"seed":0}`, `{"presencePenalty":0}`, `{"topK":2}`,
			`{"temperature":-1}`, `{"temperature":2.1}`, `{"topP":1.2}`, `{"topLogprobs":-1}`,
			`{"serviceTier":"other"}`, `{"reasoningMode":"invalid"}`, `{"verbosity":"unknown"}`,
			`{"imageContextCompression":"no"}`, `{"promptCacheTtl":"1d"}`, `{"promptCacheMode":"yes"}`, `{"promptCacheRetention":"25h"}`,
		} {
			c := cfg
			if err := json.Unmarshal([]byte(doc), &c); err != nil {
				t.Fatal(err)
			}
			if _, err := Inspect(c); err == nil {
				t.Fatal("invalid option", api, doc)
			}
		}
	}
	for _, doc := range []string{`{"temperature":0}`, `{"topP":1}`, `{"topLogprobs":0}`, `{"verbosity":"low"}`, `{"imageContextCompression":"auto"}`, `{"serviceTier":"auto"}`} {
		c := fixture(Realtime)
		if err := json.Unmarshal([]byte(doc), &c); err != nil {
			t.Fatal(err)
		}
		if _, err := Inspect(c); err == nil {
			t.Fatal("Realtime accepted", doc)
		}
	}
	c := fixture(Responses)
	base, _ := Inspect(c)
	c.Sampling = qwen4.Sampling{Temperature: new(float64)}
	zero, err := Inspect(c)
	if err != nil || zero.Identity().Configuration == base.Identity().Configuration {
		t.Fatal("zero must be distinct from omission")
	}
	c.ReasoningEffort = "high"
	if _, err := Inspect(c); err == nil {
		t.Fatal("GPT-5.4 accepted incompatible effort")
	}
}
