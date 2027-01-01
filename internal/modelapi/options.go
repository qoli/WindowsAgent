package modelapi

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/qoli/WindowsAgent/internal/qwen4"
)

// These affect a single stateless image-to-text request. Conversation,
// tools, persistence and authorization are deliberately outside the profile.
type ResponseOptions struct {
	Verbosity               string `json:"verbosity,omitempty"`
	ReasoningMode           string `json:"reasoningMode,omitempty"`
	ServiceTier             string `json:"serviceTier,omitempty"`
	ImageContextCompression string `json:"imageContextCompression,omitempty"`
	PromptCacheMode         string `json:"promptCacheMode,omitempty"`
	PromptCacheTTL          string `json:"promptCacheTtl,omitempty"`
	PromptCacheRetention    string `json:"promptCacheRetention,omitempty"`
}

func (c Config) validateOptions() (string, error) {
	if c.API == ChatCompletions {
		return c.chatSampling()
	}
	if c.ChatOptions != (ChatOptions{}) {
		return "", errors.New("Chat Completions options require openai-chat-completions")
	}
	if c.TopK != nil || c.MinP != nil || c.PresencePenalty != nil || c.FrequencyPenalty != nil ||
		c.RepetitionPenalty != nil || c.PenaltyLastN != nil || c.Seed != nil || c.LogitBias != nil {
		return "", errors.New("topK, minP, penalties, seed and logitBias require local qwen4")
	}
	if c.API != Responses {
		if c.Temperature != nil || c.TopP != nil || c.TopLogprobs != nil || c.ResponseOptions != (ResponseOptions{}) {
			return "", errors.New("Realtime does not accept sampling, logprobs or Responses-only settings")
		}
		return "", nil
	}
	switch c.Verbosity {
	case "", "low", "medium", "high":
	default:
		return "", errors.New("invalid verbosity")
	}
	switch c.ReasoningMode {
	case "", "standard", "pro":
	default:
		return "", errors.New("invalid reasoningMode")
	}
	switch c.ServiceTier {
	case "", "auto", "default", "flex", "fast", "priority", "ultrafast":
	default:
		return "", errors.New("invalid serviceTier")
	}
	switch c.ImageContextCompression {
	case "", "auto", "enabled", "disabled":
	default:
		return "", errors.New("invalid imageContextCompression")
	}
	switch c.PromptCacheMode {
	case "", "implicit", "explicit":
	default:
		return "", errors.New("invalid promptCacheMode")
	}
	switch c.PromptCacheTTL {
	case "", "30m", "12h":
	default:
		return "", errors.New("invalid promptCacheTtl")
	}
	switch c.PromptCacheRetention {
	case "", "in_memory", "24h":
	default:
		return "", errors.New("invalid promptCacheRetention")
	}
	if c.PromptCacheMode == "explicit" && c.PromptCacheTTL != "" {
		return "", errors.New("promptCacheTtl needs an active cache breakpoint, omit it with explicit mode")
	}
	if c.ReasoningEffort == "none" && c.ReasoningMode == "pro" {
		return "", errors.New("reasoningMode pro requires reasoning")
	}
	if c.Model == "gpt-6.1-terra" && c.ReasoningEffort == "minimal" {
		return "", errors.New("gpt-6.1-terra does not accept minimal reasoning")
	}
	if (c.Model == "gpt-5.4" || strings.HasPrefix(c.Model, "gpt-5.4-")) && c.ReasoningEffort != "none" && (c.Temperature != nil || c.TopP != nil || c.TopLogprobs != nil) {
		return "", errors.New("GPT-5.4 sampling and logprobs require reasoningEffort none")
	}
	sent, err := c.commonSampling()
	return strings.Join(sent, " "), err
}

func (c Config) commonSampling() ([]string, error) {
	var sent []string
	if x := c.Temperature; x != nil {
		if math.IsNaN(*x) || *x < 0 || *x > 2 {
			return nil, errors.New("temperature must be in [0,2]")
		}
		sent = append(sent, fmt.Sprintf("temperature=%g", *x))
	}
	if x := c.TopP; x != nil {
		if math.IsNaN(*x) || *x < 0 || *x > 1 {
			return nil, errors.New("topP must be in [0,1]")
		}
		sent = append(sent, fmt.Sprintf("top_p=%g", *x))
	}
	if k := c.TopLogprobs; k != nil {
		if *k < 0 || *k > 20 {
			return nil, errors.New("topLogprobs must be 0..20")
		}
		sent = append(sent, fmt.Sprintf("top_logprobs=%d", *k))
	}
	return sent, nil
}

func (c Config) applySampling(body map[string]any) {
	if c.Temperature != nil {
		body["temperature"] = *c.Temperature
	}
	if c.TopP != nil {
		body["top_p"] = *c.TopP
	}
	if c.TopLogprobs != nil {
		body["top_logprobs"] = *c.TopLogprobs
	}
}

func (c Config) applyResponseOptions(body map[string]any) {
	c.applySampling(body)
	if c.TopLogprobs != nil {
		body["include"] = []string{"message.output_text.logprobs"}
	}
	if c.Verbosity != "" {
		body["text"] = map[string]string{"verbosity": c.Verbosity}
	}
	if c.ServiceTier != "" {
		body["service_tier"] = c.ServiceTier
	}
	if c.ImageContextCompression != "" {
		body["image"] = map[string]string{"context_compression": c.ImageContextCompression}
	}
	if c.PromptCacheMode != "" || c.PromptCacheTTL != "" {
		opts := map[string]string{}
		if c.PromptCacheMode != "" {
			opts["mode"] = c.PromptCacheMode
		}
		if c.PromptCacheTTL != "" {
			opts["ttl"] = c.PromptCacheTTL
		}
		body["prompt_cache_options"] = opts
	}
	if c.PromptCacheRetention != "" {
		body["prompt_cache_retention"] = c.PromptCacheRetention
	}
}

type tokenProbability struct {
	Logprob *float64 `json:"logprob"`
	Top     []struct {
		Logprob *float64 `json:"logprob"`
	} `json:"top_logprobs"`
}

func (c Config) scores(probs []tokenProbability) (*qwen4.ScoreTrace, error) {
	if c.TopLogprobs == nil {
		return nil, nil
	}
	if len(probs) == 0 {
		return nil, errProtocol
	}
	trace := &qwen4.ScoreTrace{}
	for _, p := range probs {
		if p.Logprob == nil || *p.Logprob > 0 || len(p.Top) > *c.TopLogprobs {
			return nil, errProtocol
		}
		score := qwen4.TokenScore{Logprob: *p.Logprob}
		for _, v := range p.Top {
			if v.Logprob == nil || *v.Logprob > 0 {
				return nil, errProtocol
			}
			score.Top = append(score.Top, *v.Logprob)
		}
		trace.Scores = append(trace.Scores, score)
	}
	return trace, nil
}
