//go:build windows

package evidencestream

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel    = windows.NewLazySystemDLL("kernel32.dll")
	counter   = kernel.NewProc("QueryPerformanceCounter")
	frequency = kernel.NewProc("QueryPerformanceFrequency")
)

// Counter100ns shares the WGC SystemRelativeTime clock. Split the conversion
// to avoid overflow on machines with long uptime.
func Counter100ns() (int64, error) {
	var n, f int64
	if ok, _, _ := frequency.Call(uintptr(unsafe.Pointer(&f))); ok == 0 || f <= 0 || f > 1<<39 {
		return 0, errors.New("invalid performance counter frequency")
	}
	if ok, _, _ := counter.Call(uintptr(unsafe.Pointer(&n))); ok == 0 || n <= 0 {
		return 0, errors.New("invalid performance counter value")
	}
	return (n/f)*10_000_000 + (n%f)*10_000_000/f, nil
}
