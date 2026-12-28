//go:build !windows

package evidencestream

import "errors"

func Counter100ns() (int64, error) { return 0, errors.New("WGC clock unavailable on this platform") }
