package qwen4

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/videocapture"
)

var (
	ErrVision   = errors.New("QWEN4_VISION_FAILED")
	ErrLanguage = errors.New("QWEN4_LANGUAGE_FAILED")
	ErrPrefix   = errors.New("QWEN4_INVALID_PREFIX")
	ErrOutput   = errors.New("QWEN4_INVALID_OUTPUT")
	ErrLimit    = errors.New("QWEN4_OUTPUT_LIMIT")
	ErrPrompt   = errors.New("QWEN4_INVALID_PROMPT")
)

// Metrics are measured on one host. Windows QPC times never enter them.
type Metrics struct {
	Prompt     int     `json:"promptTokens"`
	Tokens     int     `json:"generatedTokens"`
	Reused     int     `json:"reusedTokens"`
	Accepted   int     `json:"draftAccepted"`
	Offered    int     `json:"draftOffered"`
	PrefillMS  float64 `json:"prefillMs"`
	DecodeMS   float64 `json:"decodeMs"`
	FirstMS    float64 `json:"firstTokenMs"`
	LanguageMS float64 `json:"languageMs"`
	Finish     string  `json:"finish"`
}

type Answer struct {
	Partial string `json:"-"`
	Text    string `json:"text,omitempty"`
	Metrics
}

func elapsed(begin time.Time) float64 { return float64(time.Since(begin).Microseconds()) / 1000 }

func (n *Native) prepare(ctx context.Context, width, height int, bgrx []byte) error {
	return n.encode(ctx, width, height, bgrx, n.features)
}

// Standalone vision pass for measurements. Only an ask with no pending
// image may overlap a pass into a separate destination.
func (n *Native) encode(ctx context.Context, width, height int, bgrx, dst []byte) error {
	return n.vision.exchange(ctx, func() error {
		return n.visionRecord(width, height, bgrx, dst)
	}, nil, nil)
}

type visionInput struct {
	width, height int
	pixels        []byte
	elapsedMS     float64
}

// visionRecord does the blocking Q4V1 exchange. Its caller owns the drain
// deadline, including when an outstanding GENI depends on these features.
func (n *Native) visionRecord(width, height int, bgrx, dst []byte) error {
	if len(dst) != len(n.features) || width < 1 || height < 1 || width > videocapture.MaxNativePixels/height || len(bgrx) != width*height*4 {
		return ErrVision
	}
	w := n.vision
	header := []uint32{0x31563451, uint32(width), uint32(height)}
	if err := binary.Write(w.in, binary.LittleEndian, header); err != nil {
		return fmt.Errorf("%w: %w", ErrVision, err)
	}
	if _, err := w.in.Write(bgrx); err != nil {
		return fmt.Errorf("%w: %w", ErrVision, err)
	}
	if err := readFeatures(w.out, n.plan.identity, dst); err != nil {
		return fmt.Errorf("%w: %w", ErrVision, err)
	}
	return nil
}

func readFeatures(r io.Reader, id Identity, dst []byte) error {
	if len(dst) != 20+id.ImageTokens*2048*4 {
		return ErrVision
	}
	if _, err := io.ReadFull(r, dst[:20]); err != nil {
		return err
	}
	for i, v := range []int{0x31455653, id.ImageTokens, id.Width / 32, id.Height / 32, 2048} {
		if int(binary.LittleEndian.Uint32(dst[4*i:])) != v {
			return errors.New("bad SVE1 layout")
		}
	}
	// The native producer checks every value for finiteness before emitting.
	_, err := io.ReadFull(r, dst[20:])
	return err
}

type branch struct {
	image       *visionInput
	key         uint64
	prompt      string
	limit       int
	warm        bool
	independent bool
	// For scheduling measurements only. A count is never a partial action.
	onToken func(int)
}

func (n *Native) ask(ctx context.Context, b branch) (Answer, error) {
	begin := time.Now()
	t := n.plan.tokenizer
	ids, err := t.prompt(b.prompt, b.limit)
	available := n.plan.identity.Context - len(ids) - contextReserve
	if b.limit == RemainingContext {
		b.limit = available
	}
	if err != nil || b.limit < 1 || b.limit > available {
		return Answer{}, ErrPrompt
	}
	cut := len(t.prefix)
	pin := cut
	if b.independent {
		pin = 0
	}
	tokens, metrics, err := n.generate(ctx, generation{
		start: begin, ids: ids, limit: b.limit, pin: pin, keys: []uint64{b.key},
		features: n.features, onToken: b.onToken, image: b.image,
	})
	if err != nil {
		return Answer{}, err
	}
	answer := Answer{Metrics: metrics}
	if answer.Reused != 0 && (!b.warm || b.independent || answer.Reused != cut) {
		return Answer{}, ErrPrefix
	}
	if answer.Finish == "length" {
		// A partial UTF-8 sequence cannot be presented as decoded text.
		answer.Partial, _ = t.finalText(tokens)
		return answer, ErrLimit
	}
	if answer.Finish != "stop" || len(tokens) == 0 || (tokens[len(tokens)-1] != endMessage && tokens[len(tokens)-1] != endText) {
		return Answer{}, ErrLanguage
	}
	out, err := t.finalText(tokens)
	if err != nil || strings.TrimSpace(out) == "" {
		return answer, ErrOutput
	}
	answer.Text = out
	return answer, nil
}

// generation is the internal Strata wire format. Live ask always selects
// one current image. Multi-image experiments never enter the episode API.
type generation struct {
	image      *visionInput
	start      time.Time
	ids        []int
	limit, pin int
	keys       []uint64
	features   []byte
	onToken    func(int)
}

type decodeStartKey struct{}

// WithDecodeStart signals the first generated token without exposing its contents.
// This works independently of optional tracing and answer parsing.
func WithDecodeStart(ctx context.Context, notify func()) context.Context {
	return context.WithValue(ctx, decodeStartKey{}, notify)
}

// NotifyDecodeStart marks the prefill boundary for the request owner.
func NotifyDecodeStart(ctx context.Context) {
	if started, _ := ctx.Value(decodeStartKey{}).(func()); started != nil {
		started()
	}
}

func (n *Native) generate(ctx context.Context, r generation) ([]int, Metrics, error) {
	if len(r.ids) == 0 || len(r.keys) == 0 || r.limit < 1 || r.limit > n.plan.identity.Context-len(r.ids)-contextReserve ||
		r.pin < 0 || r.pin >= len(r.ids) || len(r.features) != len(n.features)*len(r.keys) || r.image != nil && len(r.keys) != 1 {
		return nil, Metrics{}, ErrPrompt
	}
	line := []byte("GENI ")
	line = strconv.AppendInt(line, int64(r.limit), 10)
	line = append(line, " "+samplingParameters...)
	if r.pin == 0 {
		line = append(line, " ckpt=0"...)
	} else {
		line = append(line, " pin="...)
		line = strconv.AppendInt(line, int64(r.pin), 10)
	}
	line = append(line, " img_keys="...)
	for i, key := range r.keys {
		if i > 0 {
			line = append(line, ',')
		}
		line = strconv.AppendUint(line, key, 16)
	}
	line = append(line, ' ')
	line = append(line, n.pipe.path...)
	line = append(line, ' ')
	for _, id := range r.ids {
		line = strconv.AppendInt(line, int64(id), 10)
		line = append(line, ',')
	}
	line[len(line)-1] = '\n'
	var m Metrics
	var tokens []int
	w := n.language
	var linked *worker
	if r.image != nil {
		linked = n.vision
	}
	sent := make(chan struct{})
	err := w.exchange(ctx, func() error {
		if _, err := w.in.Write(line); err != nil {
			return err
		}
		close(sent)
		// Let Strata wait on this request's FIFO while MLX encodes the
		// already pinned frame. Otherwise MLX's rising wired memory can
		// trigger a model release in the idle loop. Even after STOP the
		// reader needs one complete SVE1 record before it can acknowledge.
		if im := r.image; im != nil {
			begin := time.Now()
			err := n.visionRecord(im.width, im.height, im.pixels, r.features)
			im.elapsedMS = elapsed(begin)
			if err != nil {
				// Strata may be blocked opening the FIFO. Never give it
				// partial features or leave that request for a successor.
				w.kill()
				return err
			}
			// Keep first-token and language times exclusive of vision.
			r.start = time.Now()
		}
		// GENI may reject before opening the FIFO. Read its response while
		// writing, and bound both sides even on a cancelled request.
		transfer, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			err := n.pipe.send(transfer, r.features)
			if err != nil && transfer.Err() == nil {
				w.kill()
			}
			done <- err
		}()
		var err error
		emit, _ := ctx.Value(thinkingKey{}).(func(ThinkingDelta))

		trace := thinkingStream{tokenizer: n.plan.tokenizer, emit: emit}
		tokens, m, err = readResult(w.out, r.start, len(r.ids), r.limit, func(count, id int) {
			if count == 1 {
				NotifyDecodeStart(ctx)
			}
			if r.onToken != nil {
				r.onToken(count)
			}
			trace.token(id)
		})
		trace.flush("incomplete")
		cancel()
		pipeErr := <-done
		if err != nil {
			return err
		}
		return pipeErr
	}, sent, linked)
	if err != nil {
		if errors.Is(err, ctx.Err()) || errors.Is(err, ErrVision) {
			return nil, Metrics{}, err
		}
		return nil, Metrics{}, fmt.Errorf("%w: %w", ErrLanguage, err)
	}
	m.LanguageMS = elapsed(r.start)
	return tokens, m, nil
}

func readResult(r *bufio.Reader, start time.Time, prompt, limit int, onToken func(int, int)) ([]int, Metrics, error) {
	var tokens []int
	var m Metrics
	resume := -1
	bad := errors.New("malformed Strata response")
	for range limit + prompt + 32 {
		line, err := r.ReadSlice('\n')
		if err != nil {
			return nil, m, err
		}
		f := strings.Fields(string(line))
		if len(f) < 2 {
			return nil, m, bad
		}
		switch f[0] {
		case "RESUME", "REUSED":
			n, err := strconv.Atoi(f[1])
			if err != nil || n < 0 || n > prompt || (resume >= 0 && resume != n) {
				return nil, m, bad
			}
			resume = n
		case "PP":
			if len(f) != 5 {
				return nil, m, bad
			}
		case "T":
			id, err := strconv.Atoi(f[1])
			if len(f) != 2 || err != nil || id < 0 || len(tokens) >= limit {
				return nil, m, bad
			}
			if len(tokens) == 0 {
				m.FirstMS = elapsed(start)
			}
			tokens = append(tokens, id)
			if onToken != nil {
				onToken(len(tokens), id)
			}
		case "DONE":
			if len(f) < 9 {
				return nil, m, bad
			}
			for i, p := range map[int]*int{1: &m.Tokens, 2: &m.Prompt, 6: &m.Accepted, 7: &m.Offered, 8: &m.Reused} {
				*p, err = strconv.Atoi(f[i])
				if err != nil || *p < 0 {
					return nil, m, bad
				}
			}
			for i, p := range map[int]*float64{3: &m.PrefillMS, 4: &m.DecodeMS} {
				*p, err = strconv.ParseFloat(f[i], 64)
				if err != nil || *p < 0 || math.IsNaN(*p) || math.IsInf(*p, 0) {
					return nil, m, bad
				}
			}
			m.Finish = f[5]
			if m.Prompt != prompt || m.Tokens != len(tokens) || m.Accepted > m.Offered || m.Reused > prompt ||
				(resume >= 0 && resume != m.Reused) || (m.Finish != "stop" && m.Finish != "length" && m.Finish != "cancel") {
				return nil, m, bad
			}
			return tokens, m, nil
		case "ERR", "FAIL":
			return nil, m, errors.New("Strata rejected GENI")
		default:
			return nil, m, bad
		}
	}
	return nil, m, bad
}
