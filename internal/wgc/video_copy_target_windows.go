//go:build windows && amd64

package wgc

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

const (
	d3d12DimensionBuffer    = 1
	d3d12DimensionTexture2D = 3
	d3d12LayoutRowMajor     = 1
	d3d12AllowRenderTarget  = 0x1
	d3d12AllowUAV           = 0x4
	d3d12SimultaneousAccess = 0x20
	d3d12HeapDefault        = 1
	d3d12HeapReadback       = 3
	d3d12HeapShared         = 1
	d3d12StateCommon        = 0
	d3d12StateCopyDest      = 0x400
	d3d12PlacedFootprint    = 1

	device12CreateCommandAllocator  = 9
	device12CreateCommandList       = 12
	device12CreateCommittedResource = 27
	device12GetCopyableFootprints   = 38
	list12Close                     = 9
	list12CopyTextureRegion         = 16
	resource12Map                   = 8
	resource12Unmap                 = 9
)

// Native layouts from d3d12.h. For SUBRESOURCE_INDEX the first four
// bytes of the location union are the index (always zero here).
type resourceDesc12 struct {
	Dimension                   uint32
	Alignment, Width            uint64
	Height                      uint32
	DepthOrArraySize, MipLevels uint16
	Format                      uint32
	SampleDesc                  sampleDesc
	Layout, Flags               uint32
}

type placedFootprint12 struct {
	Offset                                 uint64
	Format, Width, Height, Depth, RowPitch uint32
}

type textureLocation12 struct {
	Resource  unsafe.Pointer
	Type      uint32
	Footprint placedFootprint12
}

// One immutable command list and one persistently mapped buffer per output.
// The D3D11 view of the shared source is owned by the enclosing shaderOutput.
type videoCopyTarget struct {
	queue                            *videoCopyQueue
	texture, buffer, allocator, list unsafe.Pointer
	mapped                           unsafe.Pointer
	pitch, span                      int
	serial                           uint64
}

func (q *videoCopyQueue) createResource(heap, flags, state uint32, desc *resourceDesc12, out *unsafe.Pointer) error {
	// D3D12_HEAP_PROPERTIES, single-node visibility and creation masks.
	properties := [5]uint32{heap, 0, 0, 1, 1}
	return callHRESULTWith(q.device, device12CreateCommittedResource,
		uintptr(unsafe.Pointer(&properties)), uintptr(flags), uintptr(unsafe.Pointer(desc)),
		uintptr(state), 0, uintptr(unsafe.Pointer(iidResource12)), uintptr(unsafe.Pointer(out)))
}

func (t *videoCopyTarget) open(width, height int, texture11 *unsafe.Pointer) error {
	q := t.queue
	// D3D11 needs a render-target-capable shared texture to import this UAV.
	// COMMON is implicitly promoted for the COPY read and decays after it.
	desc := resourceDesc12{
		Dimension: d3d12DimensionTexture2D, Width: uint64(width), Height: uint32(height),
		DepthOrArraySize: 1, MipLevels: 1, Format: dxgiFormatR32Uint, SampleDesc: sampleDesc{Count: 1},
		Flags: d3d12AllowRenderTarget | d3d12AllowUAV | d3d12SimultaneousAccess,
	}
	if err := q.createResource(d3d12HeapDefault, d3d12HeapShared, d3d12StateCommon, &desc, &t.texture); err != nil {
		return fmt.Errorf("create shared video texture: %w", err)
	}
	if err := q.share(t.texture, device11OpenSharedResource1, iidTexture2D, texture11); err != nil {
		return err
	}
	var imported texture2DDesc
	syscall.SyscallN(comMethod(*texture11, 10), uintptr(*texture11), uintptr(unsafe.Pointer(&imported)))
	if imported.Width != uint32(width) || imported.Height != uint32(height) ||
		imported.Format != desc.Format || imported.BindFlags&d3d11BindUnorderedAccess == 0 {
		return errors.New("unexpected D3D11 shared video texture description")
	}

	var fp placedFootprint12
	var rows uint32
	var rowBytes, total uint64
	syscall.SyscallN(comMethod(q.device, device12GetCopyableFootprints), uintptr(q.device),
		uintptr(unsafe.Pointer(&desc)), 0, 1, 0, uintptr(unsafe.Pointer(&fp)),
		uintptr(unsafe.Pointer(&rows)), uintptr(unsafe.Pointer(&rowBytes)), uintptr(unsafe.Pointer(&total)))
	if fp.Offset != 0 || fp.Format != desc.Format || fp.Width != uint32(width) || fp.Height != uint32(height) ||
		fp.Depth != 1 || rows != uint32(height) || rowBytes != uint64(width)*4 {
		return errors.New("unexpected D3D12 video texture footprint")
	}
	span, err := videoReadbackSpan(width, height, fp.RowPitch, total)
	if err != nil {
		return err
	}
	t.span, t.pitch = span, int(fp.RowPitch)
	buffer := resourceDesc12{
		Dimension: d3d12DimensionBuffer, Width: total, Height: 1, DepthOrArraySize: 1,
		MipLevels: 1, SampleDesc: sampleDesc{Count: 1}, Layout: d3d12LayoutRowMajor,
	}
	if err := q.createResource(d3d12HeapReadback, 0, d3d12StateCopyDest, &buffer, &t.buffer); err != nil {
		return fmt.Errorf("create D3D12 readback buffer: %w", err)
	}
	if err := callHRESULTWith(t.buffer, resource12Map, 0, 0, uintptr(unsafe.Pointer(&t.mapped))); err != nil {
		return fmt.Errorf("map D3D12 readback buffer: %w", err)
	}
	if t.mapped == nil {
		return errors.New("D3D12 returned an empty readback mapping")
	}
	if err := callHRESULTWith(q.device, device12CreateCommandAllocator, d3d12CommandListCopy,
		uintptr(unsafe.Pointer(iidAllocator12)), uintptr(unsafe.Pointer(&t.allocator))); err != nil {
		return fmt.Errorf("create COPY allocator: %w", err)
	}
	if err := callHRESULTWith(q.device, device12CreateCommandList, 0, d3d12CommandListCopy,
		uintptr(t.allocator), 0, uintptr(unsafe.Pointer(iidGraphicsList)), uintptr(unsafe.Pointer(&t.list))); err != nil {
		return fmt.Errorf("create COPY command list: %w", err)
	}
	src := textureLocation12{Resource: t.texture}
	dst := textureLocation12{Resource: t.buffer, Type: d3d12PlacedFootprint, Footprint: fp}
	syscall.SyscallN(comMethod(t.list, list12CopyTextureRegion), uintptr(t.list),
		uintptr(unsafe.Pointer(&dst)), 0, 0, 0, uintptr(unsafe.Pointer(&src)), 0)
	if err := callHRESULT(t.list, list12Close); err != nil {
		return fmt.Errorf("close COPY command list: %w", err)
	}
	return nil
}

func (t *videoCopyTarget) read(consume func([]byte, int)) error {
	if t.serial == 0 || t.serial > t.queue.completed {
		return errors.New("D3D12 readback before COPY fence completion")
	}
	consume(unsafe.Slice((*byte)(t.mapped), t.span), t.pitch)
	return nil
}

func (t *videoCopyTarget) close() {
	if t.mapped != nil {
		// The CPU did not write any bytes.
		empty := [2]uintptr{}
		syscall.SyscallN(comMethod(t.buffer, resource12Unmap), uintptr(t.buffer), 0, uintptr(unsafe.Pointer(&empty)))
	}
	release(t.list)
	release(t.allocator)
	release(t.buffer)
	release(t.texture)
	*t = videoCopyTarget{}
}
