package realtime

import (
	"context"

	"github.com/qoli/WindowsAgent/internal/qwen4"
)

type thinkingTrace struct{ err error }

// Persist progress without fsync on every delta. Defer a storage error
// until the worker has finished draining the current request.
func (s *Session) thinkingContext(ctx context.Context, id string, stage Stage, index int) (context.Context, *thinkingTrace) {
	trace := new(thinkingTrace)
	if s.journal == nil {
		return ctx, trace
	}
	return qwen4.WithThinkingTrace(ctx, func(d qwen4.ThinkingDelta) {
		if trace.err == nil {
			trace.err = s.journal.appendEvent("inference.thinking", struct {
				ID    string `json:"id"`
				Stage Stage  `json:"stage"`
				Index int    `json:"index"`
				qwen4.ThinkingDelta
			}{id, stage, index, d}, false)
		}
	}), trace
}
