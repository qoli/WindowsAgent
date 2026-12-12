//go:build !windows

package clipboardcopy

import "errors"

type systemClipboard struct{}

func (systemClipboard) sequence() uint32 { return 0 }
func (systemClipboard) read(uint32, uint32) (string, error) {
	return "", errors.New("Windows required")
}
