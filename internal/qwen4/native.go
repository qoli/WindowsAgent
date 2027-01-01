package qwen4

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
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
	Logprobs *ScoreTrace `json:"logprobs,omitempty"`
	Prompt   int         `json:"promptTokens"`
	Tokens   int         `json:"generatedTokens"`
	// Included in Tokens. Do not retain the content or scores of this prefix.
	ReasoningTokens int `json:"reasoningTokens,omitempty"`
	Reused          int `json:"reusedTokens"`
	// Only Decide pins a variable length of text before the current image.
	TextPin    int     `json:"textCheckpointTokens,omitempty"`
	Accepted   int     `json:"draftAccepted"`
	Offered    int     `json:"draftOffered"`
	PrefillMS  float64 `json:"prefillMs"`
	DecodeMS   float64 `json:"decodeMs"`
	FirstMS    float64 `json:"firstTokenMs"`
	LanguageMS float64 `json:"languageMs"`
	Finish     string  `json:"finish"`
}

type Answer struct {
	ServiceTier   string `json:"serviceTier,omitempty"`
	ResolvedModel string `json:"resolvedModel,omitempty"`
	Partial       string `json:"-"`
	Text          string `json:"text,omitempty"`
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

// visionRecord does the blocking vision exchange. Its caller owns the drain
// deadline, including when an outstanding GENI depends on these features.
func (n *Native) visionRecord(width, height int, bgrx, dst []byte) error {
	if len(dst) != len(n.features) || width < 1 || height < 1 || width > videocapture.MaxNativePixels/height || len(bgrx) != width*height*4 {
		return ErrVision
	}
	if n.plan.strataVision {
		if err := n.strataRecord(width, height, bgrx, dst); err != nil {
			return fmt.Errorf("%w: %w", ErrVision, err)
		}
		return nil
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
	stability   *stabilityInput
	key         uint64
	prompt      string
	decision    *DecisionPrompt
	limit       int
	warm        bool
	independent bool
	// For scheduling measurements only. A count is never a partial action.
	onToken func(int)
}

// A checkpoint may survive a cancellation or be restored from an older
// parked chain. Only a previously issued, byte-identical text cut can resume.
// Equal-length prefixes can coexist on the active and parked chains.
func prefixDigest(ids []int) [32]byte {
	b := make([]byte, 0, 4*len(ids))
	for _, id := range ids {
		b = binary.LittleEndian.AppendUint32(b, uint32(id))
	}
	return sha256.Sum256(b)
}

func (n *Native) validTextResume(ids []int, reused int) bool {
	if reused == 0 {
		return true
	}
	if reused < 0 || reused > len(ids) {
		return false
	}
	return slices.Contains(n.textPins[reused], prefixDigest(ids[:reused]))
}

func (n *Native) rememberTextPin(prefix []int) {
	if n.textPins == nil {
		n.textPins = make(map[int][][32]byte)
	}
	sum := prefixDigest(prefix)
	hits := n.textPins[len(prefix)]
	if i := slices.Index(hits, sum); i >= 0 {
		hits = slices.Delete(hits, i, i+1)
	} else if len(hits) == cacheSlots+1 {
		hits = slices.Delete(hits, 0, 1)
	}
	n.textPins[len(prefix)] = append(hits, sum)
}

func (n *Native) ask(ctx context.Context, b branch) (Answer, error) {
	if ms := n.plan.identity.TimeoutMS; ms > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(ms)*time.Millisecond)
		defer cancel()
	}
	begin := time.Now()
	t := n.plan.tokenizer
	var ids []int
	var err error
	pin := len(t.prefix)
	if b.stability != nil {
		if b.decision != nil || !b.independent {
			return Answer{}, ErrPrompt
		}
		ids, err = t.stabilityPrompt(b.prompt, b.limit)
		pin = 0
	} else if b.decision != nil {
		if b.independent || n.plan.identity.DecisionLayout != decisionLayout {
			return Answer{}, ErrPrompt
		}
		ids, pin, err = t.decision(*b.decision, b.limit)
	} else {
		ids, err = t.prompt(b.prompt, b.limit)
		if b.independent {
			pin = 0
		}
	}
	available := n.plan.identity.Context - len(ids) - contextReserve
	if b.limit == RemainingContext {
		b.limit = available
	}
	if err != nil || b.limit < 1 || b.limit > available {
		return Answer{}, ErrPrompt
	}
	request := generation{
		start: begin, ids: ids, limit: b.limit, pin: pin, keys: []uint64{b.key},
		features: n.features, onToken: b.onToken, image: b.image,
	}
	if b.stability != nil {
		if b.image == nil && !b.warm {
			return Answer{}, ErrStale
		}
		request.stability = b.stability
		request.features = make([]byte, StabilityFrames*len(n.features))
		request.keys = make([]uint64, StabilityFrames)
		for i, o := range b.stability.earlier {
			request.keys[i] = o.key
		}
		request.keys[StabilityFrames-1] = b.key
	}
	tokens, metrics, err := n.generate(ctx, request)
	if b.decision != nil {
		metrics.TextPin = pin
		if !n.validTextResume(ids[:pin], metrics.Reused) {
			return Answer{}, ErrPrefix
		}
		// Strata can park the checkpoint before a STOP is acknowledged.
		n.rememberTextPin(ids[:pin])
	} else if metrics.Reused != 0 && (!b.warm || b.independent || metrics.Reused != pin) {
		return Answer{}, ErrPrefix
	}
	if err != nil {
		return Answer{}, err
	}
	return t.answer(tokens, metrics)
}

func (t *tokenizer) answer(tokens []int, metrics Metrics) (Answer, error) {
	if metrics.Finish != "length" && (metrics.Finish != "stop" || len(tokens) == 0 ||
		(tokens[len(tokens)-1] != endMessage && tokens[len(tokens)-1] != endText)) {
		return Answer{}, ErrLanguage
	}
	answer := Answer{Metrics: metrics}
	if t.reasoning {
		// The first control token must close the block opened by the prompt.
		// Never decode a partial thought, even for a length-limited reply.
		i := slices.IndexFunc(tokens, func(id int) bool { return id < 0 || id >= len(t.bytes) })
		if i < 0 || tokens[i] != endThink {
			answer.Logprobs = nil
			if answer.Finish == "length" {
				if i < 0 {
					answer.ReasoningTokens = len(tokens)
				}
				return answer, ErrLimit
			}
			return answer, ErrOutput
		}
		answer.ReasoningTokens = i
		tokens = tokens[i+1:]
		if answer.Logprobs != nil {
			answer.Logprobs = &ScoreTrace{Scores: answer.Logprobs.Scores[i+1:]}
		}
	}
	if answer.Finish == "length" {
		// A partial UTF-8 sequence cannot be presented as decoded text.
		answer.Partial, _ = t.decode(tokens)
		return answer, ErrLimit
	}
	out, err := t.decode(tokens)
	if err != nil || strings.TrimSpace(out) == "" {
		return answer, ErrOutput
	}
	answer.Text = out
	return answer, nil
}

// generation is the internal Strata wire format. Only Stability uses a
// multi-image request in live episodes.
type generation struct {
	stability  *stabilityInput
	image      *visionInput
	start      time.Time
	ids        []int
	limit, pin int
	keys       []uint64
	features   []byte
	onToken    func(int)
}

func (n *Native) generate(ctx context.Context, r generation) ([]int, Metrics, error) {
	if len(r.ids) == 0 || len(r.keys) == 0 || r.limit < 1 || r.limit > n.plan.identity.Context-len(r.ids)-contextReserve ||
		r.pin < 0 || r.pin >= len(r.ids) || len(r.features) != len(n.features)*len(r.keys) ||
		r.stability != nil && len(r.keys) != StabilityFrames || r.stability == nil && r.image != nil && len(r.keys) != 1 {
		return nil, Metrics{}, ErrPrompt
	}
	line := []byte("GENI ")
	line = strconv.AppendInt(line, int64(r.limit), 10)
	line = append(line, " "+n.plan.identity.Sampling...)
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
	if r.image != nil || r.stability != nil {
		linked = n.vision
	}
	sent := make(chan struct{})
	err := w.exchange(ctx, func() error {
		if _, err := w.in.Write(line); err != nil {
			return err
		}
		close(sent)
		n.traceInput(ctx, r)
		// Let Strata wait on this request's FIFO while MLX encodes the
		// already pinned frame. Otherwise MLX's rising wired memory can
		// trigger a model release in the idle loop. Even after STOP the
		// reader needs one complete SVE1 record per image to acknowledge.
		if linked != nil {
			begin := time.Now()
			var err error
			if r.stability != nil {
				err = n.encodeStability(r)
				r.stability.visionMS = elapsed(begin)
			} else {
				im := r.image
				err = n.visionRecord(im.width, im.height, im.pixels, r.features)
				im.elapsedMS = elapsed(begin)
			}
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
		tokens, m, err = readResult(w.out, r.start, len(r.ids), r.limit, r.onToken, n.plan.logprobs)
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

func readResult(r *bufio.Reader, start time.Time, prompt, limit int, onToken func(int), logprobs int) ([]int, Metrics, error) {
	var tokens []int
	var m Metrics
	if logprobs >= 0 {
		m.Logprobs = &ScoreTrace{}
	}
	resume := -1
	bad := errors.New("malformed Strata response")
	for range 2*limit + prompt + 32 {
		line, err := r.ReadSlice('\n')
		if err != nil {
			return nil, m, err
		}
		f := strings.Fields(string(line))
		if len(f) < 2 {
			return nil, m, bad
		}
		if m.Logprobs != nil && len(m.Logprobs.Scores) < len(tokens) {
			score, ok := parseScore(f, logprobs)
			if !ok {
				return nil, m, bad
			}
			m.Logprobs.Scores = append(m.Logprobs.Scores, score)
			continue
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
