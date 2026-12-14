//go:build windows && amd64

package wgc

import (
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

// Exercise a COM callback without allowing native code to dereference a
// potentially stale address. A Go stack may move during a nested call.
func TestCOMOutParameterAddress(t *testing.T) {
	var seen uintptr
	var table [128]uintptr
	table[14] = syscall.NewCallback(func(_, _, _, _, _, output uintptr) uintptr {
		seen = output
		growCallbackStack(32)
		return 0
	})
	object := unsafe.Pointer(&table)
	var mapped mappedSubresource
	if err := callHRESULTWith(unsafe.Pointer(&object), 14, 0, 0, 1, 0, uintptr(unsafe.Pointer(&mapped))); err != nil {
		t.Fatal(err)
	}
	if seen == 0 || seen != uintptr(unsafe.Pointer(&mapped)) {
		t.Fatal("COM out parameter moved during the native call")
	}
	runtime.KeepAlive(&mapped)
	runtime.KeepAlive(&table)
}

func growCallbackStack(depth int) {
	var data [8192]byte
	data[0] = byte(depth)
	if depth > 0 {
		growCallbackStack(depth - 1)
	}
	runtime.KeepAlive(&data)
}
