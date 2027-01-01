//go:build darwin || linux

package qwen4

import (
	"context"
	"strings"
	"testing"
)

func TestThinkingBoundary(t *testing.T) {
	tok := &tokenizer{bytes: []string{"\xe4", "\xb8\xad", "a", "DONE"}}
	var deltas []ThinkingDelta
	s := thinkingStream{tokenizer: tok, emit: func(d ThinkingDelta) { deltas = append(deltas, d) }}
	ids := []int{0, 1}
	for range 15 {
		ids = append(ids, 2)
	}
	ids = append(ids, endThink, 3, endMessage)
	for _, id := range ids {
		s.token(id)
	}
	s.flush("incomplete")
	if len(deltas) != 2 || deltas[0] != (ThinkingDelta{"中" + strings.Repeat("a", 14), 16, "streaming"}) || deltas[1] != (ThinkingDelta{"a", 17, "complete"}) {
		t.Fatal(deltas)
	}
	if got, err := tok.finalText(ids); err != nil || got != "DONE" {
		t.Fatal(got, err)
	}
}

func TestNativeThinkingLimit(t *testing.T) {
	n := simulated(t, "language")
	var got []ThinkingDelta
	ctx := WithThinkingTrace(context.Background(), func(d ThinkingDelta) { got = append(got, d) })
	if err := n.prepare(ctx, 1, 1, []byte{0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	a, err := n.ask(ctx, branch{key: 3, prompt: "a", limit: 1})
	if err != ErrLimit || a.Text != "" || a.Partial != "" || len(got) != 2 || got[0] != (ThinkingDelta{"yes", 1, "streaming"}) || got[1] != (ThinkingDelta{"", 1, "incomplete"}) {
		t.Fatal(a, err, got)
	}
}
