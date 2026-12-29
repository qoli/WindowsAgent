//go:build windows && amd64

// windows-intent is a per-user F9 companion. It never injects input.
package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"

	"github.com/lxn/win"
	"github.com/qoli/WindowsAgent/internal/codexremote"
	"github.com/qoli/WindowsAgent/internal/intent"
	"github.com/qoli/WindowsAgent/internal/rulefs"
)

func main() {
	runtime.LockOSThread()
	if len(os.Args) == 2 && os.Args[1] == "--quit" {
		if h := win.FindWindow(intent.WindowClass(), nil); h != 0 {
			win.PostMessage(h, win.WM_CLOSE, 0, 0)
		}
		return
	}
	if len(os.Args) > 2 {
		os.Exit(2)
	}
	local := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(local) {
		os.Exit(1)
	}
	dir, err := rulefs.EnsureDir(local, "WindowsIntent")
	if err != nil {
		os.Exit(1)
	}
	if len(os.Args) == 2 {
		os.Exit(manage(dir, os.Args[1]))
	}
	lock, err := rulefs.Lock(dir, "instance.lock", true, false)
	if err != nil {
		os.Exit(1)
	}
	defer lock.Close()
	name := filepath.Join(dir, "intent.log")
	if stat, e := os.Stat(name); e == nil && stat.Size() > 512<<10 {
		os.Rename(name, name+".old")
	}
	f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		os.Exit(1)
	}
	defer f.Close()
	// The worker forwards bounded diagnostics via the parent stderr.
	os.Stderr = f
	log.SetOutput(f)
	log.SetFlags(log.Ldate | log.Ltime | log.Lmicroseconds)
	// A GUI-subsystem process has no usable stderr for a fatal runtime error.
	if e := debug.SetCrashOutput(f, debug.CrashOptions{}); e != nil {
		log.Printf("crash_log_unavailable: %v", e)
	}
	log.Printf("start pid=%d", os.Getpid())
	defer log.Print("intent exited")
	root, err := rulefs.EnsureDir(dir, "F9")
	if err != nil {
		log.Print("intent_directory_unavailable")
		os.Exit(1)
	}
	controller, err := codexremote.Open(root)
	if err != nil {
		log.Print(codexremote.ErrorCode(err))
		os.Exit(1)
	}
	defer controller.Close()
	if err = intent.Listen(root, filepath.Join(local, "gameGuide", "windows-capture-agent", "Rules"), controller); err != nil {
		log.Printf("stopped: %v", err)
		os.Exit(1)
	}
}
