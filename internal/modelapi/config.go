// Package modelapi provides opt-in remote inference for the Go episode runner.
// Only the launcher can select an endpoint or a credential source.
package modelapi

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/qoli/WindowsAgent/internal/qwen4"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

const (
	Realtime        = "openai-realtime"
	Responses       = "openai-responses"
	ChatCompletions = "openai-chat-completions"
)

type Config struct {
	qwen4.Sampling
	ResponseOptions
	ChatOptions
	API             string `json:"api"`
	Model           string `json:"model"`
	ReasoningEffort string `json:"reasoningEffort,omitempty"`
	Endpoint        string `json:"endpoint,omitempty"`
	APIKeyEnv       string `json:"apiKeyEnv,omitempty"`
	EnvFile         string `json:"envFile,omitempty"`
	ImageDetail     string `json:"imageDetail,omitempty"`
	Width           int    `json:"width,omitempty"`
	Height          int    `json:"height,omitempty"`
	MaxOutputTokens int    `json:"maxOutputTokens,omitempty"`
	TimeoutMS       int    `json:"timeoutMs,omitempty"`
}

type Plan struct {
	config   Config
	identity qwen4.Identity
}

var (
	modelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	envName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]*$`)
	errKey  = errors.New("MODEL_API_KEY_UNAVAILABLE")
)

func (p *Plan) Identity() qwen4.Identity { return p.identity }

// Inspect validates the effective settings without looking up a secret or
// connecting. Unsupported combinations fail instead of changing effort.
func Inspect(c Config) (*Plan, error) {
	sampling, err := c.validateOptions()
	if err != nil {
		return nil, err
	}
	if !validModelID(c.Model, c.API) {
		return nil, errors.New("invalid API model ID")
	}
	if c.Width < 1 || c.Height < 1 || c.Width > videocapture.MaxNativePixels/c.Height {
		return nil, errors.New("invalid API image dimensions")
	}
	if c.MaxOutputTokens < 1 {
		return nil, errors.New("maxOutputTokens must be positive")
	}
	if c.TimeoutMS == 0 {
		c.TimeoutMS = 90000
	}
	if c.TimeoutMS < 1 || int64(c.TimeoutMS) > (1<<63-1)/1000000 {
		return nil, errors.New("invalid timeoutMs")
	}
	if c.ImageDetail == "" {
		c.ImageDetail = "high"
	}
	if c.ImageDetail != "high" && c.ImageDetail != "low" && c.ImageDetail != "auto" && !(c.ImageDetail == "original" && c.API == Responses) {
		return nil, errors.New("unsupported imageDetail for API")
	}
	scheme, path := "https", "/v1/responses"
	switch c.API {
	case ChatCompletions:
		path = "/v1/chat/completions"
		if c.MaxTokensField == "" {
			c.MaxTokensField = "max_completion_tokens"
		}
		if c.MaxTokensField != "max_tokens" && c.MaxTokensField != "max_completion_tokens" {
			return nil, errors.New("invalid maxTokensField for Chat Completions")
		}
		if c.ExpectedResponseModel != "" && !validModelID(c.ExpectedResponseModel, c.API) {
			return nil, errors.New("invalid expectedResponseModel")
		}
		switch c.ReasoningEffort {
		case "", "none", "minimal", "low", "medium", "high", "xhigh":
		default:
			return nil, errors.New("invalid Chat Completions reasoningEffort, omit for provider default")
		}
	case Realtime:
		scheme, path = "wss", "/v1/realtime"
		if c.MaxOutputTokens > 4096 {
			return nil, errors.New("Realtime maxOutputTokens exceeds 4096")
		}
		if !strings.HasPrefix(c.Model, "gpt-realtime") && c.Endpoint == "" {
			return nil, errors.New("Realtime requires a Realtime model")
		}
		switch c.ReasoningEffort {
		case "off":
			if c.Model == "gpt-realtime-2" || strings.HasPrefix(c.Model, "gpt-realtime-2.") || strings.HasPrefix(c.Model, "gpt-realtime-2-") {
				return nil, errors.New("Realtime 2 requires an explicit reasoning effort from minimal through xhigh")
			}
		case "minimal", "low", "medium", "high", "xhigh":
			if c.Model == "gpt-realtime" || strings.HasPrefix(c.Model, "gpt-realtime-mini") || strings.HasPrefix(c.Model, "gpt-realtime-1.") || strings.HasPrefix(c.Model, "gpt-realtime-2025-") {
				return nil, errors.New("this Realtime model requires reasoningEffort off")
			}
		default:
			return nil, errors.New("specify Realtime reasoningEffort: off, minimal, low, medium, high or xhigh")
		}
	case Responses:
		if strings.HasPrefix(c.Model, "gpt-realtime") {
			return nil, errors.New("Realtime models require openai-realtime")
		}
		switch c.ReasoningEffort {
		case "none", "minimal", "low", "medium", "high", "xhigh", "max":
		default:
			return nil, errors.New("specify Responses reasoningEffort: none, minimal, low, medium, high, xhigh or max")
		}
	default:
		return nil, errors.New("unknown inference API")
	}
	official := scheme + "://api.openai.com" + path
	if c.Endpoint == "" {
		c.Endpoint = official
	}
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		(u.Scheme != scheme && !privateChatHTTP(c.API, u)) {
		return nil, errors.New("invalid inference endpoint, expected " + scheme + " URL without credentials, query or fragment")
	}
	if c.APIKeyFile != "" {
		if !filepath.IsAbs(c.APIKeyFile) || c.APIKeyEnv != "" || c.EnvFile != "" {
			return nil, errors.New("apiKeyFile requires a dedicated absolute path and excludes apiKeyEnv and envFile")
		}
	} else if c.Endpoint != official && (c.APIKeyEnv == "" || strings.EqualFold(c.APIKeyEnv, "OPENAI_API_KEY")) {
		return nil, errors.New("custom endpoints require their own explicit apiKeyEnv")
	} else if c.APIKeyEnv == "" {
		c.APIKeyEnv = "OPENAI_API_KEY"
	}
	if c.APIKeyFile == "" && !envName.MatchString(c.APIKeyEnv) || c.EnvFile != "" && !filepath.IsAbs(c.EnvFile) {
		return nil, errors.New("invalid apiKeyEnv or envFile")
	}
	// Keep local paths and credential names out of the identity and journal.
	public := c
	public.EnvFile, public.APIKeyEnv, public.APIKeyFile = "", "", ""
	b, err := json.Marshal(public)
	if err != nil {
		return nil, errors.New("invalid inference settings")
	}
	// Snapshot pointer-valued options. A caller changing its config after
	// inspection must not change requests underneath a recorded identity.
	c.Sampling = qwen4.Sampling{}
	if err := json.Unmarshal(b, &c.Sampling); err != nil {
		return nil, err
	}
	id := qwen4.Identity{
		Sampling: sampling, Verbosity: c.Verbosity, ReasoningMode: c.ReasoningMode, ServiceTier: c.ServiceTier,
		ImageContextCompression: c.ImageContextCompression, PromptCacheMode: c.PromptCacheMode,
		PromptCacheTTL: c.PromptCacheTTL, PromptCacheRetention: c.PromptCacheRetention,
		API: c.API, Model: c.Model, ReasoningEffort: c.ReasoningEffort,
		ExpectedResponseModel: c.ExpectedResponseModel, MaxTokensField: c.MaxTokensField,
		Width: c.Width, Height: c.Height, ImageDetail: c.ImageDetail,
		TimeoutMS: c.TimeoutMS, MaxOutputTokens: c.MaxOutputTokens,
		Vision: "PNG", Language: c.API, DecisionLayout: "text-history-image-v1",
		Configuration: fmt.Sprintf("%x", sha256.Sum256(b)),
	}
	return &Plan{config: c, identity: id}, nil
}

func validModelID(id, api string) bool {
	if len(id) > 128 {
		return false
	}
	// Compatible gateways may namespace model IDs as organization/model.
	parts := strings.Split(id, "/")
	if len(parts) > 1 && api != ChatCompletions {
		return false
	}
	for _, part := range parts {
		if !modelID.MatchString(part) || strings.HasPrefix(part, "sk-") {
			return false
		}
	}
	return true
}

func privateChatHTTP(api string, u *url.URL) bool {
	if api != ChatCompletions || u.Scheme != "http" {
		return false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return u.Hostname() == "localhost" || err == nil && (ip.IsPrivate() || ip.IsLoopback())
}

func (c Config) key() (string, error) {
	var key string
	if c.APIKeyFile != "" {
		info, err := os.Stat(c.APIKeyFile)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 16384 {
			return "", errKey
		}
		b, err := os.ReadFile(c.APIKeyFile)
		if err != nil {
			return "", errKey
		}
		key = strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	} else if c.EnvFile == "" {
		key = os.Getenv(c.APIKeyEnv)
	} else {
		st, err := os.Stat(c.EnvFile)
		if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
			return "", errKey
		}
		f, err := os.Open(c.EnvFile)
		if err != nil {
			return "", errKey
		}
		defer f.Close()
		// Never evaluate a shell file. An explicit file is the sole source.
		scanner := bufio.NewScanner(f)
		found := false
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			name, value, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
			if !ok || strings.TrimSpace(name) != c.APIKeyEnv {
				continue
			}
			if found {
				return "", errKey
			}
			found = true
			key = strings.TrimSpace(value)
			if len(key) >= 2 && (key[0] == '"' || key[0] == '\'') && key[len(key)-1] == key[0] {
				key = key[1 : len(key)-1]
			}
		}
		if scanner.Err() != nil {
			return "", errKey
		}
	}
	if key == "" || strings.IndexFunc(key, func(r rune) bool { return r <= 32 || r >= 127 || strings.ContainsRune("$'\"\x60", r) }) >= 0 {
		return "", errKey
	}
	return key, nil
}

func (p *Plan) StartEngine(ctx context.Context, _ io.Writer) (qwen4.Engine, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key, err := p.config.key()
	if err != nil {
		return nil, err
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if u, _ := url.Parse(p.config.Endpoint); privateChatHTTP(p.config.API, u) {
		// Keep a private plain-HTTP request off the process's HTTP proxy.
		client.Transport = &http.Transport{}
	}
	return qwen4.NewImageEngine(&generator{config: p.config, client: client, key: key}), nil
}
