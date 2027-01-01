//go:build !darwin && !linux

package qwen4

import (
	"context"
	"errors"
)

var errUnsupported = errors.New("native Qwen4 requires Apple silicon")

func makeFIFO(string) error                           { return errUnsupported }
func writeFIFO(context.Context, string, []byte) error { return errUnsupported }
