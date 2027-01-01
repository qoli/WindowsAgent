package modelapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
)

// ChatOptions are supplied by a trusted launcher profile. Never infer a wire
// format or an alias from a provider name, model, URL or unsuccessful request.
type ChatOptions struct {
	ExpectedResponseModel string `json:"expectedResponseModel,omitempty"`
	MaxTokensField        string `json:"maxTokensField,omitempty"`
	APIKeyFile            string `json:"apiKeyFile,omitempty"`
}

func (c Config) chatSampling() (string, error) {
	if c.ResponseOptions != (ResponseOptions{}) || c.TopK != nil || c.MinP != nil ||
		c.RepetitionPenalty != nil || c.PenaltyLastN != nil {
		return "", errors.New("Chat Completions does not accept local or Responses-only settings")
	}
	sent, err := c.commonSampling()
	if err != nil {
		return "", err
	}
	for _, p := range []struct {
		name  string
		value *float64
	}{
		{"presence_penalty", c.PresencePenalty}, {"frequency_penalty", c.FrequencyPenalty},
	} {
		if p.value != nil {
			if math.IsNaN(*p.value) || *p.value < -2 || *p.value > 2 {
				return "", fmt.Errorf("%s must be in [-2,2]", p.name)
			}
			sent = append(sent, fmt.Sprintf("%s=%g", p.name, *p.value))
		}
	}
	if c.Seed != nil {
		if *c.Seed > math.MaxInt64 {
			return "", errors.New("Chat Completions seed exceeds signed 64-bit range")
		}
		sent = append(sent, fmt.Sprintf("seed=%d", *c.Seed))
	}
	if c.LogitBias != nil {
		if len(c.LogitBias) == 0 {
			return "", errors.New("logitBias requires token IDs")
		}
		for id, bias := range c.LogitBias {
			if id < 0 || math.IsNaN(bias) || bias < -100 || bias > 100 {
				return "", errors.New("invalid Chat Completions logitBias")
			}
		}
		raw, _ := json.Marshal(c.LogitBias)
		sent = append(sent, "logit_bias="+string(raw))
	}
	return strings.Join(sent, " "), nil
}

func (c Config) chatPayload(parts []content, limit int, system string) ([]byte, error) {
	// All parts belong to a single user turn, including the ordered images
	// from Stability and the decision prefix and suffix around a frame.
	msg := make([]map[string]any, 0, len(parts))
	for _, part := range parts {
		switch part.Type {
		case "input_text":
			msg = append(msg, map[string]any{"type": "text", "text": part.Text})
		case "input_image":
			msg = append(msg, map[string]any{"type": "image_url", "image_url": map[string]string{"url": part.ImageURL, "detail": part.Detail}})
		default:
			return nil, errProtocol
		}
	}
	messages := []map[string]any{}
	if system != "" {
		messages = append(messages, map[string]any{"role": "system", "content": system})
	}
	body := map[string]any{
		"model": c.Model, "stream": false, c.MaxTokensField: limit,
		"messages": append(messages, map[string]any{"role": "user", "content": msg}),
	}
	c.applySampling(body)
	if c.ReasoningEffort != "" {
		body["reasoning_effort"] = c.ReasoningEffort
	}
	if c.TopLogprobs != nil {
		body["logprobs"] = true
	}
	if c.PresencePenalty != nil {
		body["presence_penalty"] = *c.PresencePenalty
	}
	if c.FrequencyPenalty != nil {
		body["frequency_penalty"] = *c.FrequencyPenalty
	}
	if c.Seed != nil {
		body["seed"] = *c.Seed
	}
	if c.LogitBias != nil {
		body["logit_bias"] = c.LogitBias
	}
	return json.Marshal(body)
}

type chatResult struct {
	Model       string          `json:"model"`
	ServiceTier string          `json:"service_tier"`
	Error       json.RawMessage `json:"error"`
	Choices     []struct {
		Index   int    `json:"index"`
		Finish  string `json:"finish_reason"`
		Message struct {
			Role         string            `json:"role"`
			Content      string            `json:"content"`
			Refusal      string            `json:"refusal"`
			ToolCalls    []json.RawMessage `json:"tool_calls"`
			FunctionCall *json.RawMessage  `json:"function_call"`
		} `json:"message"`
		Logprobs struct {
			Content []tokenProbability `json:"content"`
		} `json:"logprobs"`
	} `json:"choices"`
	Usage struct {
		Prompt     int `json:"prompt_tokens"`
		Completion int `json:"completion_tokens"`
	} `json:"usage"`
}

// Normalize only the final assistant text. Provider reasoning and tool
// invocations must never become visible observations or authorized commands.
func (g *generator) chat(ctx context.Context, b []byte) (apiResult, error) {
	var res apiResult
	var reply chatResult
	if err := g.post(ctx, b, &reply); err != nil {
		return res, err
	}
	if len(reply.Error) > 0 && string(reply.Error) != "null" {
		return res, errRejected
	}
	if err := g.verifyModel(reply.Model); err != nil {
		return res, err
	}
	if len(reply.Choices) != 1 || reply.Choices[0].Index != 0 {
		return res, errProtocol
	}
	ch := reply.Choices[0]
	res.Model, res.ServiceTier = reply.Model, reply.ServiceTier
	res.Usage.Input, res.Usage.Output = reply.Usage.Prompt, reply.Usage.Completion
	switch ch.Finish {
	case "length":
		res.Status, res.IncompleteDetails.Reason = "incomplete", "max_output_tokens"
		return res, nil
	case "stop":
	case "content_filter", "function_call", "tool_calls":
		return res, errRejected
	default:
		return res, errProtocol
	}
	m := ch.Message
	if m.Refusal != "" || len(m.ToolCalls) > 0 || m.FunctionCall != nil {
		return res, errRejected
	}
	if m.Role != "assistant" || strings.Contains(m.Content, "<think>") || strings.Contains(m.Content, "</think>") {
		return res, errProtocol
	}
	res.Status = "completed"
	res.Output = []outputItem{{message: message{Type: "message", Role: m.Role, Content: []content{{Type: "output_text", Text: m.Content, Logprobs: ch.Logprobs.Content}}}}}
	return res, nil
}
