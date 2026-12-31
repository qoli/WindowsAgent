//go:build windows && !amd64

package main

import "io"

func reportTooltip(w io.Writer) error {
	_, err := io.WriteString(w, "{\"source\":\"memory\",\"status\":\"UNSUPPORTED\"}\n")
	return err
}
