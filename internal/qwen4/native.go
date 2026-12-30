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
	Text string `json:"text,omitempty"`
	Metrics
}

func elapsed(begin time.Time) float64 { return float64(time.Since(begin).Microseconds()) / 1000 }

func (n *Native) prepare(ctx context.Context, width, height int, bgrx []byte) error {
	return n.encode(ctx, width, height, bgrx, n.features)
}

// encode uses only the vision worker. A single writer may use a distinct
// destination during ask. The active feature buffer stays immutable until
// the language exchange (including FIFO transfer and drain) has finished.
func (n *Native) encode(ctx context.Context, width, height int, bgrx, dst []byte) error {
	if len(dst) != len(n.features) || width < 1 || height < 1 || width > videocapture.MaxNativePixels/height || len(bgrx) != width*height*4 {
		return ErrVision
	}
	w := n.vision
	err := w.exchange(ctx, func() error {
		header := []uint32{0x31563451, uint32(width), uint32(height)}
		if err := binary.Write(w.in, binary.LittleEndian, header); err != nil {
			return err
		}
		if _, err := w.in.Write(bgrx); err != nil {
			return err
		}
		return readFeatures(w.out, n.plan.identity, dst)
	}, nil)
	if err != nil && !errors.Is(err, ctx.Err()) {
		return fmt.Errorf("%w: %w", ErrVision, err)
	}
	return err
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
	if err != nil || len(ids)+b.limit+8 > n.plan.identity.Context {
		return Answer{}, ErrPrompt
	}
	cut := len(t.prefix)
	line := []byte("GENI ")
	line = strconv.AppendInt(line, int64(b.limit), 10)
	if b.independent {
		line = append(line, " ckpt=0"...)
	} else {
		line = append(line, " pin="...)
		line = strconv.AppendInt(line, int64(cut), 10)
	}
	line = append(line, " img_keys="...)
	line = strconv.AppendUint(line, b.key, 16)
	line = append(line, ' ')
	line = append(line, n.pipe.path...)
	line = append(line, ' ')
	for _, id := range ids {
		line = strconv.AppendInt(line, int64(id), 10)
		line = append(line, ',')
	}
	line[len(line)-1] = '\n'
	var answer Answer
	var tokens []int
	w := n.language
	sent := make(chan struct{})
	err = w.exchange(ctx, func() error {
		if _, err := w.in.Write(line); err != nil {
			return err
		}
		close(sent)
		// GENI may reject before opening the FIFO. Read its response while
		// writing, and bound both sides even on a cancelled request.
		transfer, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			err := n.pipe.send(transfer, n.features)
			if err != nil && transfer.Err() == nil {
				w.kill()
			}
			done <- err
		}()
		var err error
		tokens, answer.Metrics, err = readResult(w.out, begin, len(ids), b.limit, b.onToken)
		cancel()
		pipeErr := <-done
		if err != nil {
			return err
		}
		return pipeErr
	}, sent)
	if err != nil {
		if errors.Is(err, ctx.Err()) {
			return Answer{}, err
		}
		return Answer{}, fmt.Errorf("%w: %w", ErrLanguage, err)
	}
	answer.LanguageMS = elapsed(begin)
	if answer.Reused != 0 && (!b.warm || b.independent || answer.Reused != cut) {
		return Answer{}, ErrPrefix
	}
	if answer.Finish == "length" {
		return answer, ErrLimit
	}
	if answer.Finish != "stop" || len(tokens) == 0 || (tokens[len(tokens)-1] != endMessage && tokens[len(tokens)-1] != endText) {
		return Answer{}, ErrLanguage
	}
	out, err := t.decode(tokens)
	if err != nil || strings.TrimSpace(out) == "" {
		return answer, ErrOutput
	}
	answer.Text = out
	return answer, nil
}

func readResult(r *bufio.Reader, start time.Time, prompt, limit int, onToken func(int)) ([]int, Metrics, error) {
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
				onToken(len(tokens))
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
