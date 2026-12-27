package main

import (
	"flag"
	"runtime"
	"testing"

	"github.com/lxn/win"
)

// For interactive diagnostics, compare only with an already recorded item copy.
// No keyboard injection, clipboard writes, enumeration of unrelated items,
// raw item data or custom data contents in test output.
var formatCheck = flag.String("clipboard-formats-for", "", "digest of a previously accepted game item, opt-in only")

func TestItemClipboardFormats(t *testing.T) {
	if *formatCheck == "" {
		t.Skip("requires a specific game copy")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h, pid := game()
	if h == 0 || pid == 0 {
		t.Fatal("game is not foreground")
	}
	seq := sequence()
	if seq == 0 || !win.OpenClipboard(0) {
		t.Fatal("clipboard unavailable")
	}
	defer win.CloseClipboard()
	raw, ok := readItem(seq, pid)
	if !ok || clipboardKey(raw) != *formatCheck || h != win.GetForegroundWindow() {
		t.Fatal("copy changed or unrelated")
	}
	next := user.NewProc("EnumClipboardFormats")
	count := user.NewProc("CountClipboardFormats")
	n, _, _ := count.Call()
	if n < 1 || n > 128 {
		t.Fatal("unexpected format count")
	}
	formats := make([]uintptr, 0, n)
	var id uintptr
	for len(formats) < int(n) {
		id, _, _ = next.Call(id)
		if id == 0 {
			t.Fatal("cannot enumerate all formats")
		}
		formats = append(formats, id)
	}
	if sequence() != seq {
		t.Fatal("sequence changed")
	}
	t.Logf("verified game item. Format IDs=%v unchanged clipboard=true", formats)
}
