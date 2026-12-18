//go:build windows && amd64

package main

import "github.com/lxn/win"

func foreground(pid uint32, w, h int32) bool {
	hwnd := win.GetForegroundWindow()
	var cur uint32
	var r win.RECT
	var point win.POINT
	return hwnd != 0 && win.GetWindowThreadProcessId(hwnd, &cur) != 0 && cur == pid && win.GetClientRect(hwnd, &r) && r.Right == w && r.Bottom == h && win.ClientToScreen(hwnd, &point) && point.X == 0 && point.Y == 0
}
