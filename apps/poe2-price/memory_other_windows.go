//go:build windows && !amd64

package main

import (
	"context"
	"io"
)

func currentTooltip(context.Context, uintptr, uint32) (memoryItem, string) {
	return memoryItem{}, "UNSUPPORTED_LAYOUT"
}

func reportTooltip(w io.Writer) error {
	_, err := io.WriteString(w, "{\"source\":\"memory\",\"status\":\"UNSUPPORTED\"}\n")
	return err
}
