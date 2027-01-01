package qwen4

import (
	"context"
	"strings"
	"unicode/utf8"
)

// ThinkingDelta belongs only to the private episode trace. Never include
// it in Answer, IPC responses, action parsing or subsequent model inputs.
type ThinkingDelta struct {
	Text   string `json:"text,omitempty"`
	Tokens int    `json:"tokens"`
	State  string `json:"state"`
}

type thinkingKey struct{}

// WithThinkingTrace attaches an observer for one local inference. The
// observer runs synchronously, independently of the token-count callback.
func WithThinkingTrace(ctx context.Context, emit func(ThinkingDelta)) context.Context {
	return context.WithValue(ctx, thinkingKey{}, emit)
}

type thinkingStream struct {
	tokenizer *tokenizer
	emit      func(ThinkingDelta)
	buffer    strings.Builder
	tokens    int
}

func (s *thinkingStream) token(id int) {
	if s.emit == nil {
		return
	}
	if id == endThink {
		s.flush("complete")
		return
	}
	if id < 0 || id >= len(s.tokenizer.bytes) {
		s.flush("incomplete")
		return
	}
	s.tokens++
	s.buffer.WriteString(s.tokenizer.bytes[id])
	if s.tokens == 1 || s.tokens%16 == 0 {
		s.flush("streaming")
	}
}
func (s *thinkingStream) flush(state string) {
	if s.emit == nil {
		return
	}
	text := s.buffer.String()
	if !utf8.ValidString(text) {
		if state == "streaming" {
			return
		}
		// Preserve only the valid prefix on a torn codepoint.
		for i, r := range text {
			if r == utf8.RuneError {
				_, n := utf8.DecodeRuneInString(text[i:])
				if n == 1 {
					text = text[:i]
					break
				}
			}
		}
		state = "incomplete"
	}
	s.emit(ThinkingDelta{Text: text, Tokens: s.tokens, State: state})
	s.buffer.Reset()
	if state != "streaming" {
		s.emit = nil
	}
}
