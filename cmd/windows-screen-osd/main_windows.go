//go:build windows && amd64

// windows-screen-osd draws a single local channel without owning the hotkey.
package main

import (
	"os"
	"runtime"

	"github.com/qoli/WindowsAgent/internal/screenosd"
)

func main() {
	runtime.LockOSThread()
	if len(os.Args) != 3 || os.Args[1] != "--channel" {
		os.Exit(2)
	}
	if err := screenosd.Run(os.Args[2]); err != nil {
		os.Exit(1)
	}
}
