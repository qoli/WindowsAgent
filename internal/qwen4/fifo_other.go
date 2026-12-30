//go:build !darwin && !linux

package qwen4

import (
	"context"
	"errors"
	"os"
)

var errUnsupported = errors.New("native Qwen4 requires Apple silicon")

func makeFIFO(string) error                           { return errUnsupported }
func writeFIFO(context.Context, string, []byte) error { return errUnsupported }
func visionPair() (*os.File, *os.File, error)         { return nil, nil, errUnsupported }
