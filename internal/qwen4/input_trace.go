package qwen4

import (
	"context"
	"strconv"
	"strings"
)

// ModelInput describes the language worker request, excluding local FIFO paths
// and binary vision features. IDs include the full prefix even on cache hits.
type ModelInput struct {
	Text      string   `json:"text"`
	IDs       []int    `json:"ids"`
	ImageKeys []string `json:"imageKeys"`
	Pin       int      `json:"pin"`
	Limit     int      `json:"limit"`
	Sampling  string   `json:"sampling"`
}

type inputSinkKey struct{}

// WithInputTrace observes a completed request write, never speculative
// tokenizations such as FitsDecision. The callback runs before Ask returns.
func WithInputTrace(ctx context.Context, sink func(ModelInput)) context.Context {
	return context.WithValue(ctx, inputSinkKey{}, sink)
}

func (n *Native) traceInput(ctx context.Context, r generation) {
	sink, ok := ctx.Value(inputSinkKey{}).(func(ModelInput))
	if !ok {
		return
	}
	var text strings.Builder
	for _, id := range r.ids {
		if tag, ok := controlTokens[id]; ok {
			text.WriteString(tag)
		} else {
			text.WriteString(n.plan.tokenizer.bytes[id])
		}
	}
	input := ModelInput{Text: text.String(), IDs: append([]int(nil), r.ids...), Pin: r.pin, Limit: r.limit, Sampling: n.plan.identity.Sampling}
	for _, key := range r.keys {
		input.ImageKeys = append(input.ImageKeys, strconv.FormatUint(key, 16))
	}
	sink(input)
}

type responseSinkKey struct{}

// WithResponseTrace observes decoded output before cancellation or frame
// invalidation can drop the result. The callback must not authorize an action.
func WithResponseTrace(ctx context.Context, sink func(Answer, float64)) context.Context {
	return context.WithValue(ctx, responseSinkKey{}, sink)
}
