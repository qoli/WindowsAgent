//go:build !windows

package companion

import (
	"context"
	"errors"
)

var errPlatform = errors.New("resident Companion signals require Windows")

func Signal(string, string) error { return errPlatform }
func watchSignals(context.Context, string, context.CancelFunc) (<-chan struct{}, error) {
	return nil, errPlatform
}
