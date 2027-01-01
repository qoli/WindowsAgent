package qwen4

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Pointers distinguish a value of zero (notably greedy decoding) from an
// omitted option. Resolve them once, before starting the native worker.
type Sampling struct {
	Temperature *float64 `json:"temperature,omitempty"`
	TopP        *float64 `json:"topP,omitempty"`
	TopLogprobs *int     `json:"topLogprobs,omitempty"`
	StrataSampling
}

type StrataSampling struct {
	TopK              *int            `json:"topK,omitempty"`
	MinP              *float64        `json:"minP,omitempty"`
	PresencePenalty   *float64        `json:"presencePenalty,omitempty"`
	FrequencyPenalty  *float64        `json:"frequencyPenalty,omitempty"`
	RepetitionPenalty *float64        `json:"repetitionPenalty,omitempty"`
	PenaltyLastN      *int            `json:"penaltyLastN,omitempty"`
	Seed              *uint64         `json:"seed,omitempty"`
	LogitBias         map[int]float64 `json:"logitBias,omitempty"`
}

func valueOr[T any](v *T, fallback T) T {
	if v == nil {
		return fallback
	}
	return *v
}

// Strata parses floating point fields with strtof. Reject values which
// would turn into zero or infinity at the worker boundary.
func nativeNumber(x float64) bool {
	f := float32(x)
	return !math.IsNaN(x) && !math.IsInf(float64(f), 0) && (x == 0 || f != 0)
}

const vocabSize = 248320

// WithDefaults returns the effective local sampler. Zero seed denotes
// fresh randomness and omitted logprobs remain disabled.
func (s Sampling) WithDefaults() Sampling {
	s.Temperature = defaulted(s.Temperature, 1)
	s.TopP = defaulted(s.TopP, 0.95)
	s.TopK = defaulted(s.TopK, 20)
	s.MinP = defaulted(s.MinP, 0)
	s.PresencePenalty = defaulted(s.PresencePenalty, 0)
	s.FrequencyPenalty = defaulted(s.FrequencyPenalty, 0)
	s.RepetitionPenalty = defaulted(s.RepetitionPenalty, 1)
	s.PenaltyLastN = defaulted(s.PenaltyLastN, 0)
	s.Seed = defaulted(s.Seed, 0)
	return s
}

func defaulted[T any](v *T, fallback T) *T {
	if v == nil {
		return &fallback
	}
	return v
}

func (s Sampling) parameters() (string, error) {
	s = s.WithDefaults()
	temp, topP := *s.Temperature, *s.TopP
	topK, minP := *s.TopK, *s.MinP
	presence, frequency := *s.PresencePenalty, *s.FrequencyPenalty
	repeat, window := *s.RepetitionPenalty, *s.PenaltyLastN
	switch {
	case !nativeNumber(temp) || temp < 0:
		return "", errors.New("temperature must be a finite nonnegative Strata value")
	case !nativeNumber(topP) || topP <= 0 || topP > 1:
		return "", errors.New("Qwen4 topP must be in (0,1]")
	case topK < 1 || topK > 64:
		return "", errors.New("Qwen4 topK must be 1..64")
	case !nativeNumber(minP) || minP < 0 || minP > 1:
		return "", errors.New("minP must be in [0,1]")
	case !nativeNumber(presence) || !nativeNumber(frequency) || !nativeNumber(repeat) || repeat <= 0:
		return "", errors.New("penalties must be finite and repetitionPenalty positive")
	case window < 0 || window > 4096:
		return "", errors.New("penaltyLastN must be 0..4096")
	case window == 0 && (presence != 0 || frequency != 0 || repeat != 1):
		return "", errors.New("set penaltyLastN to 1..4096 to enable non-neutral penalties")
	case s.TopLogprobs != nil && (*s.TopLogprobs < 0 || *s.TopLogprobs > 20):
		return "", errors.New("topLogprobs must be 0..20")
	}
	// Preserve the original GENI request and fingerprint for default sampling.
	temperature := strconv.FormatFloat(temp, 'g', -1, 64)
	if temp == 1 {
		temperature = "1.0"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "temperature=%s top_p=%g top_k=%d min_p=%g penalty_present=%g penalty_repeat=%g", temperature, topP, topK, minP, presence, repeat)
	if frequency != 0 {
		fmt.Fprintf(&b, " penalty_freq=%g", frequency)
	}
	if window != 0 {
		fmt.Fprintf(&b, " penalty_last_n=%d", window)
	}
	if seed := *s.Seed; seed != 0 {
		fmt.Fprintf(&b, " seed=%d", seed)
	}
	if s.LogitBias != nil {
		if len(s.LogitBias) == 0 {
			return "", errors.New("logitBias requires token IDs")
		}
		ids := make([]int, 0, len(s.LogitBias))
		banned := 0
		for id, bias := range s.LogitBias {
			if id < 0 || id >= vocabSize || !nativeNumber(bias) || bias < -100 || bias > 100 || bias > -100 && float32(bias) == -100 {
				return "", errors.New("logitBias requires Qwen4 token IDs and values in [-100,100]")
			}
			if bias == -100 {
				banned++
			}
			ids = append(ids, id)
		}
		if banned == vocabSize {
			return "", errors.New("logitBias bans the entire vocabulary")
		}
		slices.Sort(ids)
		b.WriteString(" logit_bias=")
		for i, id := range ids {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, "%d:%g", id, s.LogitBias[id])
		}
	}
	if s.TopLogprobs != nil {
		fmt.Fprintf(&b, " logprobs=%d", *s.TopLogprobs)
	}
	return b.String(), nil
}

// Keep only scores in the journal. Token IDs and alternative text could
// reconstruct answers that the episode intentionally redacts.
type ScoreTrace struct {
	Scores []TokenScore `json:"scores"`
}

type TokenScore struct {
	Logprob float64   `json:"logprob"`
	Top     []float64 `json:"topLogprobs,omitempty"`
}

func parseScore(f []string, k int) (TokenScore, bool) {
	var s TokenScore
	if len(f) != k+2 || f[0] != "LP" {
		return s, false
	}
	for i, v := range f[1:] {
		if i > 0 {
			raw, number, ok := strings.Cut(v, ":")
			id, err := strconv.Atoi(raw)
			if !ok || err != nil || id < 0 || id >= vocabSize {
				return s, false
			}
			v = number
		}
		p, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(p) || math.IsInf(p, 0) || p > 0 {
			return s, false
		}
		if i == 0 {
			s.Logprob = p
		} else {
			s.Top = append(s.Top, p)
		}
	}
	return s, true
}
