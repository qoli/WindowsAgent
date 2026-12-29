//go:build windows && amd64

package wgc

import (
	"errors"
	"unsafe"

	"github.com/qoli/WindowsAgent/internal/capture"
)

var (
	coIncrementMTAUsage = modOle32.NewProc("CoIncrementMTAUsage")
	coDecrementMTAUsage = modOle32.NewProc("CoDecrementMTAUsage")
)

// Protected by Capturer.captureGate. The recorder owns one MTA reference
// across finite runs. WinRT initialization on the capture thread stays
// balanced for every run. Closing the last apartment after each session
// can unload GraphicsCapture.dll while a WGC worker is still returning.
type videoRuntime struct {
	mtaCookie uintptr
	retiring  *videoCopyQueue
}

func (v *videoRuntime) start() error {
	if err := v.retirePrevious(); err != nil {
		return err
	}
	if v.mtaCookie != 0 {
		return nil
	}
	var cookie uintptr
	hr, _, _ := coIncrementMTAUsage.Call(uintptr(unsafe.Pointer(&cookie)))
	if err := checkHRESULT(hr, "CoIncrementMTAUsage"); err != nil || cookie == 0 {
		return capture.Failure("capture_device_failed", "failed to keep the Evidence COM apartment active", err)
	}
	v.mtaCookie = cookie
	return nil
}

func (v *videoRuntime) finish(p *videoPipeline, runErr error) error {
	err := p.close()
	if errors.Is(err, errCopyDrainTimeout) {
		v.retiring = p.copies
	}
	if err == nil || errors.Is(runErr, err) {
		return runErr
	}
	return errors.Join(runErr, capture.Failure("capture_readback_failed", "failed to retire Evidence GPU readback", err))
}

func (v *videoRuntime) retirePrevious() error {
	if v.retiring == nil {
		return nil
	}
	err := v.retiring.waitIdle(0)
	if errors.Is(err, errCopyDrainTimeout) {
		return capture.Failure("capture_device_failed", "previous video COPY queue is still in flight", err)
	}
	v.retiring.close()
	v.retiring = nil
	if err != nil {
		return capture.Failure("capture_device_failed", "previous video COPY device was lost", err)
	}
	return nil
}

// CloseVideo releases the recorder's MTA reference after its run controller
// has stopped. A screenshot-only capturer never acquires this reference.
func (c *Capturer) CloseVideo() error {
	select {
	case c.captureGate <- struct{}{}:
		defer func() { <-c.captureGate }()
	default:
		return errors.New("cannot close the Evidence runtime during capture")
	}
	err := c.video.retirePrevious()
	if cookie := c.video.mtaCookie; cookie != 0 {
		c.video.mtaCookie = 0
		hr, _, _ := coDecrementMTAUsage.Call(cookie)
		if closeErr := checkHRESULT(hr, "CoDecrementMTAUsage"); closeErr != nil {
			return errors.Join(err, closeErr)
		}
	}
	return err
}
