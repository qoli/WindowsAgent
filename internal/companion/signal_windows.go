package companion

import (
	"context"
	"encoding/hex"
	"errors"

	"golang.org/x/sys/windows"
)

// The fingerprint identifies a session-local event. It is public and grants
// no access to the paired TLS channel or account. No address travels in a wake.
func eventName(pin, op string) (*uint16, error) {
	b, err := hex.DecodeString(pin)
	if err != nil || len(b) != 32 || (op != "wake" && op != "stop") {
		return nil, errors.New("invalid Companion signal")
	}
	return windows.UTF16PtrFromString(`Local\WindowsAgent.Companion.` + pin + "." + op)
}

func Signal(pin, op string) error {
	name, err := eventName(pin, op)
	if err != nil {
		return err
	}
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, name)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.SetEvent(h)
}

func watchSignals(ctx context.Context, pin string, cancel context.CancelFunc) (<-chan struct{}, error) {
	var handles []windows.Handle
	closeAll := func() {
		for _, h := range handles {
			windows.CloseHandle(h)
		}
	}
	for _, op := range []string{"stop", "wake"} {
		name, err := eventName(pin, op)
		if err != nil {
			closeAll()
			return nil, err
		}
		h, err := windows.CreateEvent(nil, 0, 0, name)
		if h != 0 {
			handles = append(handles, h)
		}
		if err != nil {
			closeAll()
			return nil, err
		}
	}
	ch := make(chan struct{}, 1)
	go func() {
		defer closeAll()
		done := make(chan struct{})
		stop := context.AfterFunc(ctx, func() { windows.SetEvent(handles[0]); close(done) })
		defer func() {
			if !stop() {
				<-done
			}
		}()
		for {
			idx, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
			if err != nil {
				close(ch)
				return
			}
			if idx == windows.WAIT_OBJECT_0 {
				cancel()
				return
			}
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}()
	return ch, nil
}
