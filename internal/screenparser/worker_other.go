//go:build !windows

package screenparser

import "os/exec"

func configureWorker(*exec.Cmd) {}
