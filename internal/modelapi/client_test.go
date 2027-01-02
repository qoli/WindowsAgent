package modelapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/qoli/WindowsAgent/internal/qwen4"
)

func tinyInput() qwen4.ImageRequest {
	return qwen4.ImageRequest{After: "observe", Images: []qwen4.Image{{Width: 1, Height: 2, Pixels: []byte{255, 0, 0, 0, 0, 0, 255, 0}}}, Limit: 125}
}

func localGenerator(t *testing.T, api string, h http.HandlerFunc) *generator {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	c := fixture(api)
	c.Endpoint = srv.URL
	if api == Realtime {
		c.Endpoint = "wss" + strings.TrimPrefix(srv.URL, "https")
	}
	p, err := Inspect(c)
	if err != nil {
		t.Fatal(err)
	}
	g := &generator{config: p.config, client: srv.Client(), key: "fixture-key"}
	t.Cleanup(g.Close)
	return g
}

func TestResponsesRequest(t *testing.T) {
	g := localGenerator(t, Responses, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input     []message
			Model     string
			Store     *bool
			Reasoning struct{ Effort string }
			Limit     int `json:"max_output_tokens"`
		}
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer fixture-key" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Limit != 125 || req.Model != "gpt-5.4" || req.Store == nil || *req.Store || req.Reasoning.Effort != "none" || len(req.Input) != 1 {
			t.Error("bad request")
			return
		}
		parts := req.Input[0].Content
		if len(parts) != 3 || parts[0].Text != "history" || parts[1].Type != "input_image" || parts[1].Detail != "high" || parts[2].Text != "read" {
			t.Error("decision layout")
			return
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(parts[1].ImageURL, "data:image/png;base64,"))
		if err != nil {
			t.Error(err)
			return
		}
		im, err := png.Decode(bytes.NewReader(raw))
		if err != nil || im.Bounds().Dx() != 2 || im.Bounds().Dy() != 2 {
			t.Error("PNG size")
			return
		}
		red, _, blue, alpha := im.At(0, 0).RGBA()
		if red <= blue || alpha != 65535 {
			t.Error("inverted image")
		}
		fmt.Fprint(w, `{"model":"gpt-5.4-2026-03-05","status":"completed","output":[{"type":"reasoning"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"HANDOFF"}]}],"usage":{"input_tokens":100,"output_tokens":4}}`)
	})
	r := tinyInput()
	r.Before = "history"
	r.After = "read"
	a, err := g.Generate(context.Background(), r)
	if err != nil || a.Text != "HANDOFF" || a.ResolvedModel != "gpt-5.4-2026-03-05" || a.Prompt != 100 || a.Tokens != 4 || a.Finish != "stop" {
		t.Fatal(a, err)
	}
}

func TestRealtimeMultiImageAndTextOnly(t *testing.T) {
	var connections atomic.Int32
	g := localGenerator(t, Realtime, func(w http.ResponseWriter, r *http.Request) {
		connections.Add(1)
		if r.URL.Query().Get("model") != "gpt-realtime-2.1" || r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("bad connect")
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		send := func(s string) {
			if err := c.Write(ctx, websocket.MessageText, []byte(s)); err != nil {
				t.Error(err)
			}
		}
		send(`{"type":"session.created","session":{"model":"gpt-realtime-2.1"}}`)
		for i, count := range []int{4, 1} {
			_, b, err := c.Read(ctx)
			var req struct {
				Type     string
				Response struct {
					Conversation string
					Input        []message
					Reasoning    struct{ Effort string }
					Output       []string `json:"output_modalities"`
					Limit        int      `json:"max_output_tokens"`
					Choice       string   `json:"tool_choice"`
				}
			}
			if err != nil || json.Unmarshal(b, &req) != nil || req.Type != "response.create" {
				t.Error("missing request")
				return
			}
			o := req.Response
			if o.Conversation != "none" || o.Reasoning.Effort != "medium" || o.Choice != "none" || o.Limit != 125 || len(o.Output) != 1 || o.Output[0] != "text" || len(o.Input) != count+1 {
				t.Error("bad response configuration")
				return
			}
			for j, item := range o.Input {
				if len(item.Content) != 1 || item.Role != "user" || j < count && item.Content[0].Type != "input_image" || j == count && item.Content[0].Text != "observe" {
					t.Error("wrong part order")
					return
				}
			}
			send(fmt.Sprintf(`{"type":"response.created","response":{"id":"r%d"}}`, i))
			send(`{"type":"response.output_text.delta","delta":"IGNORE"}`)
			send(fmt.Sprintf(`{"type":"response.done","response":{"id":"r%d","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"READY"}]}],"usage":{"input_tokens":34,"output_tokens":2}}}`, i))
		}
	})
	for _, n := range []int{4, 1} {
		r := tinyInput()
		for len(r.Images) < n {
			r.Images = append(r.Images, r.Images[0])
		}
		a, err := g.Generate(context.Background(), r)
		if err != nil || a.Text != "READY" || a.ResolvedModel != "gpt-realtime-2.1" || a.Tokens != 2 {
			t.Fatal(a, err)
		}
	}
	if connections.Load() != 1 {
		t.Fatal("expected one persistent connection")
	}
}

func TestNoPartialAnswersOrFallback(t *testing.T) {
	for _, tc := range []struct {
		status   int
		response string
		want     error
	}{
		{401, "fixture-key", errRejected},
		{200, `{"model":`, errProtocol},
		{200, `{"model":"gpt-5.4-mini","status":"completed"}`, errModel},
		{200, `{"model":"gpt-5.4","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}`, qwen4.ErrLimit},
		{200, `{"model":"gpt-5.4","status":"completed","output":[{"type":"function_call"}],"usage":{"input_tokens":10,"output_tokens":3}}`, errProtocol},
	} {
		var calls atomic.Int32
		g := localGenerator(t, Responses, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.response)
		})
		a, err := g.Generate(context.Background(), tinyInput())
		if !errors.Is(err, tc.want) || strings.Contains(err.Error(), "fixture-key") || a.Text != "" || calls.Load() != 1 {
			t.Fatal(err)
		}
	}
}

func TestResponsesDisconnectNeverReturnsPartialAction(t *testing.T) {
	var calls atomic.Int32
	g := localGenerator(t, Responses, func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			panic(http.ErrAbortHandler) // connection lost before headers
		case 2:
			w.Header().Set("Content-Length", "500")
			fmt.Fprint(w, `{"model":"gpt-5.4","status":"completed"`)
		default:
			fmt.Fprint(w, `{"model":"gpt-5.4","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"DONE"}]}],"usage":{"input_tokens":100,"output_tokens":1}}`)
		}
	})
	for i := int32(1); i <= 2; i++ {
		a, err := g.Generate(context.Background(), tinyInput())
		if err != qwen4.ErrModelTransport || a.Text != "" || calls.Load() != i {
			t.Fatal("expected one interrupted request", a, err, calls.Load())
		}
	}
	if a, err := g.Generate(context.Background(), tinyInput()); err != nil || a.Text != "DONE" || calls.Load() != 3 {
		t.Fatal(a, err, calls.Load())
	}
}

func TestResponsesHTTP2StreamReset(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			t.Error("expected HTTP/2")
		}
		panic(http.ErrAbortHandler)
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	g := generator{config: fixture(Responses), client: server.Client(), key: "fixture-key"}
	g.config.Endpoint, g.config.TimeoutMS = server.URL, 5000
	defer g.Close()
	if a, err := g.Generate(context.Background(), tinyInput()); err != qwen4.ErrModelTransport || a.Text != "" {
		t.Fatal(a, err)
	}
}

func TestRealtimeDisconnectDropsPartialAnswerAndConnection(t *testing.T) {
	var connections atomic.Int32
	g := localGenerator(t, Realtime, func(w http.ResponseWriter, r *http.Request) {
		n := connections.Add(1)
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		send := func(payload string) {
			if err := c.Write(ctx, websocket.MessageText, []byte(payload)); err != nil {
				t.Error(err)
			}
		}
		send(`{"type":"session.created","session":{"model":"gpt-realtime-2.1"}}`)
		if _, _, err := c.Read(ctx); err != nil {
			t.Error(err)
			return
		}
		send(`{"type":"response.created","response":{"id":"r"}}`)
		if n == 1 {
			send(`{"type":"response.output_text.delta","delta":"DONE"}`)
			return
		}
		send(`{"type":"response.done","response":{"id":"r","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"READY"}]}],"usage":{"input_tokens":34,"output_tokens":2}}}`)
	})
	if a, err := g.Generate(context.Background(), tinyInput()); err != qwen4.ErrModelTransport || a.Text != "" || g.conn != nil || connections.Load() != 1 {
		t.Fatal(a, err, connections.Load())
	}
	if a, err := g.Generate(context.Background(), tinyInput()); err != nil || a.Text != "READY" || connections.Load() != 2 {
		t.Fatal(a, err, connections.Load())
	}
}

func TestTransportRecoveryExcludesRejections(t *testing.T) {
	g := localGenerator(t, Realtime, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "denied", http.StatusForbidden)
	})
	if _, err := g.Generate(context.Background(), tinyInput()); !errors.Is(err, errRejected) {
		t.Fatal(err)
	}
	if err := socketError(websocket.CloseError{Code: websocket.StatusPolicyViolation}); err != errRejected {
		t.Fatal(err)
	}
	for _, err := range []error{http.ErrSchemeMismatch, http.ErrNotSupported, websocket.ErrMessageTooBig} {
		if connectionError(err) != errProtocol {
			t.Fatal("protocol failure treated as a disconnect", err)
		}
	}
}

func TestCancellationInterruptsRealtime(t *testing.T) {
	received := make(chan struct{})
	g := localGenerator(t, Realtime, func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		if c.Write(ctx, websocket.MessageText, []byte(`{"type":"session.created","session":{"model":"gpt-realtime-2.1"}}`)) != nil {
			return
		}
		if _, _, e := c.Read(ctx); e != nil {
			return
		}
		close(received)
		c.Read(ctx)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	go func() {
		select {
		case <-received:
			cancel()
		case <-ctx.Done():
		}
	}()
	a, err := g.Generate(ctx, tinyInput())
	if !errors.Is(err, context.Canceled) || a.Text != "" || g.conn != nil {
		t.Fatal(err)
	}
}

func TestOnlyFinalAnswerCanBecomeCommand(t *testing.T) {
	const note = `{"type":"message","role":"assistant","phase":"commentary","status":"completed","content":[{"type":"output_text","text":"DONE"}]}`
	const final = `{"type":"message","role":"assistant","phase":"final_answer","status":"completed","content":[{"type":"output_text","text":"HANDOFF"}]}`
	legacy := strings.Replace(final, `"phase":"final_answer",`, "", 1)
	for _, tc := range []struct {
		items string
		valid bool
	}{
		{note + "," + final, true}, {final, true}, {legacy, true},
		{note, false}, {note + "," + legacy, false}, {final + "," + note, false},
		{final + "," + final, false}, {legacy + "," + legacy, false},
		{strings.Replace(final, "completed", "incomplete", 1), false},
		{strings.Replace(final, "final_answer", "unknown", 1), false},
	} {
		var result apiResult
		if err := json.Unmarshal([]byte(`{"output":[`+tc.items+`]}`), &result); err != nil {
			t.Fatal(err)
		}
		part, err := finalContent(result.Output)
		if tc.valid && (err != nil || part.Text != "HANDOFF") || !tc.valid && (!errors.Is(err, errProtocol) || part.Text != "") {
			t.Fatalf("unexpected answer %q, %v for %s", part.Text, err, tc.items)
		}
	}
}

func TestDecisionSystemRole(t *testing.T) {
	for _, api := range []string{ChatCompletions, Responses, Realtime} {
		c := fixture(api)
		r := tinyInput()
		r.System = "decision role"
		b, err := c.payload(context.Background(), r)
		if err != nil {
			t.Fatal(err)
		}
		var d struct {
			Instructions string
			Response     struct{ Instructions string }
			Messages     []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if err = json.Unmarshal(b, &d); err != nil {
			t.Fatal(err)
		}
		switch api {
		case ChatCompletions:
			if len(d.Messages) != 2 || d.Messages[0].Role != "system" || string(d.Messages[0].Content) != `"decision role"` || d.Messages[1].Role != "user" {
				t.Fatal(string(b))
			}
		case Responses:
			if d.Instructions != r.System {
				t.Fatal(string(b))
			}
		case Realtime:
			if d.Response.Instructions != r.System {
				t.Fatal(string(b))
			}
		}
	}
}
