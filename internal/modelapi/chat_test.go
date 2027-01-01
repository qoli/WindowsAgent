package modelapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qoli/WindowsAgent/internal/qwen4"
)

func TestChatRequestAndAnswer(t *testing.T) {
	g := localGenerator(t, ChatCompletions, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer fixture-key" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("bad request")
			return
		}
		var messages []struct {
			Role    string
			Content []struct {
				Type, Text string
				Image      struct{ URL, Detail string } `json:"image_url"`
			}
		}
		if json.Unmarshal(body["messages"], &messages) != nil || len(messages) != 1 || messages[0].Role != "user" {
			t.Error("expected one user message")
			return
		}
		delete(body, "messages")
		b, _ := json.Marshal(body)
		if string(b) != `{"max_completion_tokens":125,"model":"vendor/vision","stream":false}` {
			t.Error(string(b))
		}
		parts := messages[0].Content
		if len(parts) != 6 || parts[0].Type != "text" || parts[0].Text != "history" || parts[5].Type != "text" || parts[5].Text != "read" {
			t.Error("text placement")
			return
		}
		for i, part := range parts[1:5] {
			if part.Type != "image_url" || !strings.HasPrefix(part.Image.URL, "data:image/png;base64,") || part.Image.Detail != "high" || (i > 0 && parts[i].Image.URL == part.Image.URL) {
				t.Error("missing image", i)
			}
		}
		fmt.Fprint(w, `{"model":"vendor/vision","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","reasoning_content":"DONE","content":"READY"}}],"usage":{"prompt_tokens":312,"completion_tokens":7}}`)
	})
	r := qwen4.ImageRequest{Before: "history", After: "read", Limit: qwen4.RemainingContext}
	for i := range 4 {
		im := tinyInput().Images[0]
		im.Pixels[2] = byte(i * 50)
		r.Images = append(r.Images, im)
	}
	a, err := g.Generate(context.Background(), r)
	if err != nil || a.Text != "READY" || a.Finish != "stop" || a.ResolvedModel != "vendor/vision" || a.Prompt != 312 || a.Tokens != 7 {
		t.Fatal(err, a)
	}
}

func TestChatProfileAliasSamplingAndScores(t *testing.T) {
	g := localGenerator(t, ChatCompletions, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("request")
			return
		}
		b, _ := json.Marshal(body)
		const want = `{"frequency_penalty":-0.2,"logit_bias":{"12":-3},"logprobs":true,"max_tokens":70,"messages":[{"content":[{"text":"test","type":"text"}],"role":"user"}],"model":"vendor/vision","presence_penalty":0,"reasoning_effort":"low","seed":0,"stream":false,"temperature":0,"top_logprobs":1,"top_p":0.8}`
		if string(b) != want {
			t.Error(string(b))
		}
		fmt.Fprint(w, `{"model":"actual-1","choices":[{"message":{"role":"assistant","content":"WAIT"},"finish_reason":"stop","logprobs":{"content":[{"logprob":-0.3,"top_logprobs":[{"logprob":-0.1}]}]}}],"usage":{"prompt_tokens":33,"completion_tokens":1}}`)
	})
	c := g.config
	if err := json.Unmarshal([]byte(`{"expectedResponseModel":"actual-1","maxTokensField":"max_tokens","temperature":0,"topP":0.8,"seed":0,"reasoningEffort":"low","logitBias":{"12":-3},"topLogprobs":1,"presencePenalty":0,"frequencyPenalty":-0.2}`), &c); err != nil {
		t.Fatal(err)
	}
	p, err := Inspect(c)
	if err != nil {
		t.Fatal(err)
	}
	c.LogitBias[12] = 2
	g.config = p.config
	a, err := g.Generate(context.Background(), qwen4.ImageRequest{After: "test", Limit: 70})
	if err != nil || a.ResolvedModel != "actual-1" || a.Text != "WAIT" || a.Logprobs == nil || len(a.Logprobs.Scores) != 1 || a.Logprobs.Scores[0].Top[0] != -0.1 {
		t.Fatal(a, err)
	}
	if !errors.Is(g.verifyModel("vendor/vision"), errModel) || !errors.Is(g.verifyModel("actual-1-2026-12-01"), errModel) {
		t.Fatal("wrong response model accepted")
	}
}

func TestChatRejectsUnsafeAnswers(t *testing.T) {
	const ok = `{"role":"assistant","content":"DONE"}`
	for _, tc := range []struct {
		finish, msg string
		want        error
	}{
		{"length", ok, qwen4.ErrLimit}, {"tool_calls", ok, errRejected}, {"content_filter", ok, errRejected}, {"", ok, errProtocol},
		{"stop", `{"role":"user","content":"DONE"}`, errProtocol},
		{"stop", `{"role":"assistant","content":null,"reasoning_content":"DONE"}`, errProtocol},
		{"stop", `{"role":"assistant","content":"<think>DONE</think>"}`, errProtocol},
		{"stop", `{"role":"assistant","content":"DONE","refusal":"rejected"}`, errRejected},
		{"stop", `{"role":"assistant","content":"DONE","tool_calls":[{}]}`, errRejected},
		{"stop", `{"role":"assistant","content":"DONE","function_call":{}}`, errRejected},
	} {
		g := localGenerator(t, ChatCompletions, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"model":"vendor/vision","choices":[{"finish_reason":%q,"message":%s}],"usage":{"prompt_tokens":12,"completion_tokens":4}}`, tc.finish, tc.msg)
		})
		a, err := g.Generate(context.Background(), tinyInput())
		if !errors.Is(err, tc.want) || a.Text != "" || tc.finish == "length" && a.Finish != "length" {
			t.Fatal(tc, err, a)
		}
	}
}

func TestChatCredentialAndTransport(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer test-only" {
			t.Error("missing provider credential")
		}
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c := fixture(ChatCompletions)
	c.Endpoint, c.APIKeyEnv, c.APIKeyFile = srv.URL+"/chat/completions", "", filepath.Join(t.TempDir(), "private.key")
	p, err := Inspect(c)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(p.Identity())
	if strings.Contains(string(b), "private.key") || strings.Contains(string(b), srv.URL) {
		t.Fatal("private info")
	}
	if _, err = p.StartEngine(context.Background(), nil); !errors.Is(err, errKey) {
		t.Fatal("unexpected fallback")
	}
	for _, k := range []string{"", "x\ny\n", "$(command)", "test-only\r\n"} {
		if err = os.WriteFile(c.APIKeyFile, []byte(k), 0600); err != nil {
			t.Fatal(err)
		}
		e, err := p.StartEngine(context.Background(), nil)
		if k != "test-only\r\n" {
			if !errors.Is(err, errKey) {
				t.Fatal("invalid key accepted")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.(qwen4.ImageGenerator).Generate(context.Background(), tinyInput())
		e.Close()
		if !errors.Is(err, errRejected) || !strings.Contains(err.Error(), "HTTP 307") || calls.Load() != 1 {
			t.Fatal(err, calls.Load())
		}
	}
}

func TestChatConfigConstraints(t *testing.T) {
	for _, raw := range []string{
		`{"model":"bad//id"}`, `{"endpoint":"http://service.example/v1"}`, `{"endpoint":"http://203.0.113.4/v1"}`, `{"endpoint":"http://127.0.0.1/v1?token=x"}`,
		`{"endpoint":"https://service.example/v1","apiKeyEnv":"OPENAI_API_KEY"}`, `{"apiKeyFile":"relative.key","apiKeyEnv":""}`,
		`{"maxTokensField":"model"}`, `{"reasoningEffort":"unknown"}`, `{"expectedResponseModel":"bad value"}`, `{"imageDetail":"original"}`,
		`{"presencePenalty":-3}`, `{"frequencyPenalty":3}`, `{"seed":9223372036854775808}`, `{"logitBias":{"-1":0}}`, `{"topK":1}`, `{"promptCacheTtl":"30m"}`,
	} {
		c := fixture(ChatCompletions)
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			t.Fatal(err)
		}
		if _, err := Inspect(c); err == nil {
			t.Error(raw)
		}
	}
	for _, api := range []string{Responses, Realtime} {
		c := fixture(api)
		c.ExpectedResponseModel = "different"
		if _, err := Inspect(c); err == nil {
			t.Error(api)
		}
	}
}
