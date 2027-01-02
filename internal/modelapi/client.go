package modelapi

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/image/draw"

	"github.com/qoli/WindowsAgent/internal/qwen4"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

var (
	errProtocol = errors.New("MODEL_API_INVALID_RESPONSE")
	errRejected = errors.New("MODEL_API_REQUEST_REJECTED")
	errModel    = errors.New("MODEL_API_MODEL_MISMATCH")
)

// HTTP/2 resets need not wrap a net.OpError or EOF. Classify the failure
// at the transfer boundary, without leaking URLs or matching error text.
// Explicit TLS and protocol failures still stop the episode.
func connectionError(err error) error {
	var cert *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var protocol *http.ProtocolError
	if errors.As(err, &cert) || errors.As(err, &record) || errors.As(err, &protocol) ||
		errors.Is(err, http.ErrSchemeMismatch) || errors.Is(err, websocket.ErrMessageTooBig) {
		return errProtocol
	}
	return qwen4.ErrModelTransport
}

// One owner serializes requests. No network operation is retried.
type generator struct {
	config   Config
	client   *http.Client
	key      string
	conn     *websocket.Conn
	resolved string
}

func (g *generator) Close() {
	g.disconnect()
	g.client.CloseIdleConnections()
	g.key = ""
}

type content struct {
	Logprobs []tokenProbability `json:"logprobs,omitempty"`
	Type     string             `json:"type"`
	Text     string             `json:"text,omitempty"`
	ImageURL string             `json:"image_url,omitempty"`
	Detail   string             `json:"detail,omitempty"`
}
type message struct {
	Type    string    `json:"type"`
	Role    string    `json:"role"`
	Content []content `json:"content"`
}

func (c Config) picture(im qwen4.Image) (content, error) {
	w, h := im.Width, im.Height
	if w < 1 || h < 1 || w > videocapture.MaxNativePixels/h || len(im.Pixels) != w*h*4 {
		return content{}, qwen4.ErrRequest
	}
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		row := im.Pixels[(h-y-1)*w*4:][:w*4]
		dst := src.Pix[y*src.Stride:][:w*4]
		for i := 0; i < len(row); i += 4 {
			dst[i], dst[i+1], dst[i+2], dst[i+3] = row[i+2], row[i+1], row[i], 255
		}
	}
	if w != c.Width || h != c.Height {
		dst := image.NewRGBA(image.Rect(0, 0, c.Width, c.Height))
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		src = dst
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, src); err != nil {
		return content{}, err
	}
	return content{Type: "input_image", Detail: c.ImageDetail, ImageURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}, nil
}

func (c Config) payload(ctx context.Context, r qwen4.ImageRequest) ([]byte, error) {
	if r.Limit == qwen4.RemainingContext {
		r.Limit = c.MaxOutputTokens
	}
	if r.Limit < 1 || r.Limit > c.MaxOutputTokens || (len(r.Images) == 0 && c.API != ChatCompletions) || strings.TrimSpace(r.Before+r.After) == "" {
		return nil, qwen4.ErrRequest
	}
	var parts []content
	if r.Before != "" {
		parts = append(parts, content{Type: "input_text", Text: r.Before})
	}
	for _, im := range r.Images {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pic, err := c.picture(im)
		if err != nil {
			return nil, err
		}
		parts = append(parts, pic)
	}
	if r.After != "" {
		parts = append(parts, content{Type: "input_text", Text: r.After})
	}
	if c.API == ChatCompletions {
		return c.chatPayload(parts, r.Limit, r.System)
	}
	body := map[string]any{"max_output_tokens": r.Limit}
	if c.ReasoningEffort != "off" {
		reasoning := map[string]string{"effort": c.ReasoningEffort}
		if c.ReasoningMode != "" {
			reasoning["mode"] = c.ReasoningMode
		}
		body["reasoning"] = reasoning
	}
	if c.API == Realtime {
		// Use the same image order as the offline comparison. A response never
		// inherits the server's history or modifies the default conversation.
		input := make([]message, 0, len(parts))
		for _, part := range parts {
			input = append(input, message{"message", "user", []content{part}})
		}
		body["input"], body["conversation"], body["instructions"] = input, "none", r.System
		body["output_modalities"] = []string{"text"}
		body["tools"], body["tool_choice"] = []any{}, "none"
		return json.Marshal(map[string]any{"type": "response.create", "response": body})
	}
	if r.System != "" {
		body["instructions"] = r.System
	}
	body["input"] = []message{{"message", "user", parts}}
	body["model"], body["store"] = c.Model, false
	c.applyResponseOptions(body)
	return json.Marshal(body)
}

type outputItem struct {
	message
	Phase  string `json:"phase"`
	Status string `json:"status"`
}

// A completed response can contain assistant commentary followed by the
// final answer. Never interpret commentary as a command or observation.
// Older models may send one unphased message.
func finalContent(output []outputItem) (content, error) {
	var answer content
	var phased bool
	for _, item := range output {
		if item.Type == "reasoning" {
			continue
		}
		if item.Type != "message" || item.Role != "assistant" || (item.Status != "" && item.Status != "completed") ||
			len(item.Content) != 1 || item.Content[0].Type != "output_text" || answer.Type != "" {
			return content{}, errProtocol
		}
		switch item.Phase {
		case "commentary":
			phased = true
			continue
		case "final_answer":
		case "":
			if phased {
				return content{}, errProtocol
			}
		default:
			return content{}, errProtocol
		}
		answer = item.Content[0]
	}
	if strings.TrimSpace(answer.Text) == "" {
		return content{}, errProtocol
	}
	return answer, nil
}

type apiResult struct {
	ServiceTier   string       `json:"service_tier"`
	ID            string       `json:"id"`
	Model         string       `json:"model"`
	Status        string       `json:"status"`
	Output        []outputItem `json:"output"`
	StatusDetails struct {
		Reason string `json:"reason"`
	} `json:"status_details"`
	IncompleteDetails struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Usage struct {
		Input  int `json:"input_tokens"`
		Output int `json:"output_tokens"`
	} `json:"usage"`
}

func (g *generator) verifyModel(model string) error {
	// A model alias can resolve to a dated snapshot. Pin that snapshot for
	// the episode and never accept a different family or size.
	if expected := g.config.ExpectedResponseModel; expected != "" {
		if model != expected {
			return errModel
		}
	} else if model != g.config.Model {
		suffix, ok := strings.CutPrefix(model, g.config.Model+"-")
		if !ok {
			return errModel
		}
		if _, err := time.Parse("2006-01-02", suffix); err != nil {
			return errModel
		}
	}
	if g.resolved != "" && model != g.resolved {
		return errModel
	}
	g.resolved = model
	return nil
}

func (g *generator) Generate(ctx context.Context, r qwen4.ImageRequest) (qwen4.Answer, error) {
	var a qwen4.Answer
	ctx, cancel := context.WithTimeout(ctx, time.Duration(g.config.TimeoutMS)*time.Millisecond)
	defer cancel()
	b, err := g.config.payload(ctx, r)
	if err != nil {
		return a, err
	}
	start := time.Now()
	var result apiResult
	switch g.config.API {
	case Realtime:
		result, err = g.socket(ctx, b)
	case ChatCompletions:
		result, err = g.chat(ctx, b)
	case Responses:
		if err = g.post(ctx, b, &result); err == nil {
			err = g.verifyModel(result.Model)
		}
	default:
		return a, qwen4.ErrRequest
	}
	if ctx.Err() != nil {
		return a, ctx.Err()
	}
	if err != nil {
		return a, err
	}
	a.ResolvedModel = g.resolved
	a.ServiceTier = result.ServiceTier
	a.LanguageMS = float64(time.Since(start).Microseconds()) / 1000
	a.Prompt, a.Tokens = result.Usage.Input, result.Usage.Output
	if result.Status == "incomplete" && (result.StatusDetails.Reason == "max_output_tokens" || result.IncompleteDetails.Reason == "max_output_tokens") {
		a.Finish = "length"
		return a, qwen4.ErrLimit
	}
	if result.Status != "completed" {
		return a, errRejected
	}
	if a.Prompt <= 0 || a.Tokens <= 0 {
		return a, errProtocol
	}
	answer, err := finalContent(result.Output)
	if err != nil {
		return qwen4.Answer{}, err
	}
	a.Text = answer.Text
	a.Logprobs, err = g.config.scores(answer.Logprobs)
	if err != nil {
		return qwen4.Answer{}, err
	}
	a.Finish = "stop"
	return a, nil
}

func (g *generator) post(ctx context.Context, b []byte, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.config.Endpoint, bytes.NewReader(b))
	if err != nil {
		return qwen4.ErrRequest
	}
	req.Header.Set("Authorization", "Bearer "+g.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.client.Do(req)
	if err != nil {
		return connectionError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: HTTP %d", errRejected, resp.StatusCode)
	}
	const limit = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return connectionError(err)
	}
	if len(raw) > limit || json.Unmarshal(raw, result) != nil {
		return errProtocol
	}
	return nil
}
