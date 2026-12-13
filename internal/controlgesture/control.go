// Package controlgesture guards an internal Rule gesture that requires logical
// left Ctrl at an already observed pointer position. It never moves the cursor.
package controlgesture

import (
	"context"
	"errors"
	"time"

	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

type Driver interface {
	ControlModifier(ctx context.Context, mapped, down bool) error
	CheckControlState(ctx context.Context, x, y int, ctrl bool) error
}

type Guard struct {
	Driver          Driver
	X, Y            int
	Mapped          bool
	CheckForeground func() error
}

func (g Guard) Check(ctx context.Context, ctrl bool) error {
	if g.Driver == nil || g.CheckForeground == nil || g.X < 0 || g.Y < 0 {
		return errors.New("incomplete Ctrl gesture guard")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := g.CheckForeground(); err != nil {
		return err
	}
	return g.Driver.CheckControlState(ctx, g.X, g.Y, ctrl)
}

// Hold calls perform exactly once after stable logical Ctrl, or never. The
// caller owns input serialization and must verify the released state afterwards.
func (g Guard) Hold(ctx context.Context, sleep func(context.Context, time.Duration) error, perform func() error) (err error) {
	if sleep == nil || perform == nil {
		return errors.New("incomplete Ctrl gesture")
	}
	if err = g.Check(ctx, false); err != nil {
		return err
	}
	if err = g.Driver.ControlModifier(ctx, g.Mapped, true); err != nil {
		return err
	}
	defer func() {
		if release := g.Driver.ControlModifier(context.WithoutCancel(ctx), g.Mapped, false); release != nil {
			err = errors.Join(err, &windowsinput.ReleaseError{Cause: release})
		}
	}()
	for range 3 {
		if err = sleep(ctx, 12*time.Millisecond); err != nil {
			return err
		}
		if err = g.Check(ctx, true); err != nil {
			return err
		}
	}
	return perform()
}
