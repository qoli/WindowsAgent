package realtime

import (
	"context"

	"github.com/qoli/WindowsAgent/internal/qwen4"
)

const stabilityInstructions = "Are the main objects in the same positions in these four consecutive frames? Check if any items are moving or appearing, especially in the last frame. " +
	"READY means the layout is still enough to act on. " +
	"WAIT means the layout is changing or loading. " +
	"Ignore cursors and clocks. " +
	"Answer with exactly one word: READY or WAIT. " +
	"No explanation."

// Preserve the full guide shared with Decide. End with this stage's own
// question so the model answers the stability check instead of picking an action.
func (t Task) stabilityPrompt() string {
	prompt := "Shared guide (context for stability only):\n" + t.Guide
	if t.StabilityPrompt != "" {
		prompt += "\n\nStability guidance:\n" + t.StabilityPrompt
	}
	return prompt + "\n\nStability check:\n" + stabilityInstructions
}

// Collect the earlier frames in sequence order. Begin supplies a newer
// frame for the final slot before inference starts.
func (s *Session) startWindow(ctx context.Context, frames *qwen4.StabilityWindow, after uint64) (uint64, error) {
	for i := range len(frames) - 1 {
		p, err := s.stream.Latest(ctx, after)
		if err != nil {
			return 0, err
		}
		if p == nil || p.Sequence <= after || p.Invalid == nil || p.Source == nil {
			return 0, ErrFrame
		}
		if i > 0 {
			if err := compareBinding(frames[i-1], p); err != nil {
				return 0, err
			}
		}
		frames[i] = p
		after = p.Sequence
	}
	return after, nil
}
