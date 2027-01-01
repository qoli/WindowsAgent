package windowsinput

import (
	"context"
	"time"

	"github.com/qoli/WindowsAgent/internal/pointermotion"
)

// Give message-driven input consumers a position/hover update before pressing
// the button. The button hold starts only after this movement phase completes.
const pointerMoveSettleTime = pointermotion.PressDelay

func clickAfterPointerMove(ctx context.Context, beforeButtonDown, click func() error) error {
	timer := time.NewTimer(pointerMoveSettleTime)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	}
	if beforeButtonDown != nil {
		if err := beforeButtonDown(); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return click()
}
