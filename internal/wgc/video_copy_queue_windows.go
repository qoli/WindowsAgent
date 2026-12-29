//go:build windows && amd64

package wgc

import (
	"errors"
	"fmt"
	"math"
	"syscall"
	"time"
	"unsafe"

	"github.com/whiteboxsolutions/go-ole"
	"golang.org/x/sys/windows"
)

var (
	createD3D12Device = windows.NewLazySystemDLL("d3d12.dll").NewProc("D3D12CreateDevice")

	iidDevice11_5   = ole.NewGUID("{8ffde202-a0e7-45df-9e01-e837801b5ea0}")
	iidContext11_4  = ole.NewGUID("{917600da-f58c-4c33-98d8-3e15b390fa24}")
	iidFence11      = ole.NewGUID("{affde9d1-1df7-4bb7-8a34-0f46251dab80}")
	iidDevice12     = ole.NewGUID("{189819f1-1db6-4b57-be54-1821339b85f7}")
	iidQueue12      = ole.NewGUID("{0ec870a6-5d7e-4c22-8cfc-5baae07616ed}")
	iidFence12      = ole.NewGUID("{0a753dcf-c4d8-4b91-adf6-be5a60d95a76}")
	iidResource12   = ole.NewGUID("{696442be-a72e-4059-bc79-5b5c98040fad}")
	iidAllocator12  = ole.NewGUID("{6102dee4-af59-4b09-b999-b44d73f09b24}")
	iidGraphicsList = ole.NewGUID("{5b160d0f-ac1b-4185-8ba8-b3ae42a5a455}")

	errCopyUnsupported  = errors.New("display adapter does not support D3D12 video readback")
	errCopyDrainTimeout = errors.New("video COPY queue did not retire before the shutdown deadline")
)

// All interfaces belong to the monitor's adapter and the locked WGC thread.
// The shared fence orders D3D11 -> COPY. Only the private completion fence
// permits CPU reads, command list resubmission, or reuse of a shared texture.
type videoCopyQueue struct {
	device11, context11, signal11 unsafe.Pointer
	device, queue, ready, done    unsafe.Pointer
	submitted, completed          uint64
	unmarked                      bool // ExecuteCommandLists succeeded but Signal failed
	lost                          error
	retained                      []*videoCopyTarget
}

const (
	d3dFeatureLevel11    = 0xb000
	d3d12CommandListCopy = 3
	d3d12FenceShared     = 1

	// COM slots in d3d11_1.h, d3d11_3.h, d3d11_4.h and d3d12.h.
	device11OpenSharedResource1    = 48
	device11OpenSharedFence        = 67
	context11Signal                = 147
	device12CreateCommandQueue     = 8
	device12CreateSharedHandle     = 31
	device12CreateFence            = 36
	device12GetDeviceRemovedReason = 37
	queue12ExecuteCommandLists     = 10
	queue12Signal                  = 14
	queue12Wait                    = 15
	fence12GetCompletedValue       = 8
)

func newVideoCopyQueue(adapter, device, immediate unsafe.Pointer) (*videoCopyQueue, error) {
	if err := createD3D12Device.Find(); err != nil {
		return nil, fmt.Errorf("resolve D3D12CreateDevice: %w", err)
	}
	q := &videoCopyQueue{}
	hr, _, _ := createD3D12Device.Call(uintptr(adapter), d3dFeatureLevel11,
		uintptr(unsafe.Pointer(iidDevice12)), uintptr(unsafe.Pointer(&q.device)))
	// Negotiate the adapter capability once, before starting WGC. An
	// allocation, interop or execution failure must never switch backends.
	if uint32(hr) == 0x887a0004 || uint32(hr) == 0x80004002 { // DXGI_ERROR_UNSUPPORTED, E_NOINTERFACE
		return nil, fmt.Errorf("%w (HRESULT %#08x)", errCopyUnsupported, uint32(hr))
	}
	if err := checkHRESULT(hr, "D3D12CreateDevice"); err != nil {
		return nil, err
	}
	if err := q.open(device, immediate); err != nil {
		q.close()
		return nil, err
	}
	return q, nil
}

func (q *videoCopyQueue) open(device, immediate unsafe.Pointer) error {
	if err := queryInterface(device, iidDevice11_5, &q.device11); err != nil {
		return fmt.Errorf("query ID3D11Device5: %w", err)
	}
	if err := queryInterface(immediate, iidContext11_4, &q.context11); err != nil {
		return fmt.Errorf("query ID3D11DeviceContext4: %w", err)
	}
	// D3D12_COMMAND_QUEUE_DESC: COPY, normal priority, no flags, single node.
	desc := [4]uint32{d3d12CommandListCopy, 0, 0, 0}
	if err := callHRESULTWith(q.device, device12CreateCommandQueue, uintptr(unsafe.Pointer(&desc)),
		uintptr(unsafe.Pointer(iidQueue12)), uintptr(unsafe.Pointer(&q.queue))); err != nil {
		return fmt.Errorf("create D3D12 COPY queue: %w", err)
	}
	if err := callHRESULTWith(q.device, device12CreateFence, 0, d3d12FenceShared,
		uintptr(unsafe.Pointer(iidFence12)), uintptr(unsafe.Pointer(&q.ready))); err != nil {
		return fmt.Errorf("create shared shader fence: %w", err)
	}
	if err := callHRESULTWith(q.device, device12CreateFence, 0, 0,
		uintptr(unsafe.Pointer(iidFence12)), uintptr(unsafe.Pointer(&q.done))); err != nil {
		return fmt.Errorf("create readback completion fence: %w", err)
	}
	return q.share(q.ready, device11OpenSharedFence, iidFence11, &q.signal11)
}

// A temporary, unnamed, non-inheritable NT handle is sufficient for import
// into the D3D11 device in this process. Each API then owns its COM reference.
func (q *videoCopyQueue) share(resource unsafe.Pointer, method int, iid *ole.GUID, out *unsafe.Pointer) error {
	var handle windows.Handle
	if err := callHRESULTWith(q.device, device12CreateSharedHandle, uintptr(resource), 0,
		windows.GENERIC_ALL, 0, uintptr(unsafe.Pointer(&handle))); err != nil {
		return fmt.Errorf("create D3D12 shared handle: %w", err)
	}
	defer windows.CloseHandle(handle)
	if err := callHRESULTWith(q.device11, method, uintptr(handle), uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(out))); err != nil {
		return fmt.Errorf("import D3D12 object into D3D11: %w", err)
	}
	return nil
}

func (q *videoCopyQueue) closeD3D11() {
	release(q.signal11)
	release(q.context11)
	release(q.device11)
	q.signal11, q.context11, q.device11 = nil, nil, nil
}

func (q *videoCopyQueue) close() {
	q.closeD3D11()
	for _, t := range q.retained {
		t.close()
	}
	release(q.done)
	release(q.ready)
	release(q.queue)
	release(q.device)
	*q = videoCopyQueue{}
}

func (q *videoCopyQueue) waitIdle(timeout time.Duration) error {
	// ExecuteCommandLists has no return value. After a failed Signal, try
	// only a retirement marker, never replay a copy or deliver its pixels.
	if q.unmarked && q.lost == nil {
		q.unmarked = callHRESULTWith(q.queue, queue12Signal, uintptr(q.done), uintptr(q.submitted)) != nil
	}
	deadline := time.Now().Add(timeout)
	for {
		ok, err := q.complete(q.submitted)
		if ok || err != nil {
			return err
		}
		if !time.Now().Before(deadline) {
			return errCopyDrainTimeout
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// Both projections of one WGC frame share a single fence value. Queue.Wait
// is a GPU-side dependency, never a wait on the capture thread.
func (q *videoCopyQueue) submit(scaled, native *videoCopyTarget) (uint64, error) {
	if q.lost != nil {
		return 0, q.lost
	}
	if q.unmarked {
		return 0, errors.New("previous COPY submission has no completion signal")
	}
	var lists [2]unsafe.Pointer
	count := 0
	for _, target := range []*videoCopyTarget{scaled, native} {
		if target == nil {
			continue
		}
		if target.serial > q.completed {
			return 0, errors.New("D3D12 readback surface is still in flight")
		}
		lists[count] = target.list
		count++
	}
	if count == 0 {
		return 0, nil
	}
	value := q.submitted + 1
	if err := callHRESULTWith(q.context11, context11Signal, uintptr(q.signal11), uintptr(value)); err != nil {
		return 0, fmt.Errorf("signal D3D11 shader fence: %w", err)
	}
	syscall.SyscallN(comMethod(q.context11, 111), uintptr(q.context11)) // Flush
	if err := callHRESULTWith(q.queue, queue12Wait, uintptr(q.ready), uintptr(value)); err != nil {
		return 0, fmt.Errorf("wait for D3D11 shader on COPY queue: %w", err)
	}
	syscall.SyscallN(comMethod(q.queue, queue12ExecuteCommandLists), uintptr(q.queue),
		uintptr(count), uintptr(unsafe.Pointer(&lists[0])))
	q.submitted = value
	if scaled != nil {
		scaled.serial = value
	}
	if native != nil {
		native.serial = value
	}
	if err := callHRESULTWith(q.queue, queue12Signal, uintptr(q.done), uintptr(value)); err != nil {
		q.unmarked = true
		return 0, fmt.Errorf("signal D3D12 readback completion: %w", err)
	}
	return value, nil
}

func (q *videoCopyQueue) complete(value uint64) (bool, error) {
	if q.lost != nil {
		return false, q.lost
	}
	if value <= q.completed {
		return true, nil
	}
	done, _, _ := syscall.SyscallN(comMethod(q.done, fence12GetCompletedValue), uintptr(q.done))
	if done == math.MaxUint64 {
		// GetCompletedValue uses UINT64_MAX for device loss, not success.
		q.lost = errors.New("D3D12 readback completion fence lost")
		if err := callHRESULT(q.device, device12GetDeviceRemovedReason); err != nil {
			q.lost = fmt.Errorf("D3D12 readback device removed: %w", err)
		}
		return false, q.lost
	}
	q.completed = uint64(done)
	return q.completed >= value, nil
}
