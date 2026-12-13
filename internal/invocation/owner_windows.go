package invocation

import (
	"errors"

	"golang.org/x/sys/windows"
)

// The named object's lifetime is the lease. Do not take thread-affine mutex
// ownership: the last handle closes on shutdown or process termination.
func acquireOwner(key string) (func() error, error) {
	name, err := windows.UTF16PtrFromString(`Global\WindowsAgent.ActionOwner.` + key)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateMutex(nil, false, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(h)
		return nil, ErrJournalOwned
	}
	if err != nil {
		return nil, err
	}
	return func() error { return windows.CloseHandle(h) }, nil
}
