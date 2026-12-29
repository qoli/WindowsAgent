//go:build windows && amd64

package wgc

import (
	"fmt"
	"math"
	"syscall"
	"time"
	"unsafe"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

// One source copy can feed several output sizes on the same immediate
// context. All COM resources stay on the owning locked WGC thread.
type shaderInput struct {
	texture, view unsafe.Pointer
	width, height int
}
type shaderOutput struct {
	texture, view, constants, staging unsafe.Pointer
	target                            *videoCopyTarget
	width, height                     int
}

func (in *shaderInput) close() {
	release(in.view)
	release(in.texture)
	*in = shaderInput{}
}
func (out *shaderOutput) close() {
	release(out.staging)
	release(out.constants)
	release(out.view)
	release(out.texture)
	if out.target != nil {
		out.target.close()
	}
	*out = shaderOutput{}
}

func (in *shaderInput) open(frame capturedFrame, sourceWidth, sourceHeight int) error {
	inputDesc := texture2DDesc{
		Width: uint32(sourceWidth), Height: uint32(sourceHeight),
		MipLevels: 1, ArraySize: 1, Format: frame.pixelFormat,
		SampleDesc: sampleDesc{Count: 1}, Usage: d3d11UsageDefault,
		BindFlags: d3d11BindShaderResource,
	}
	if err := callHRESULTWith(
		frame.device, 5,
		uintptr(unsafe.Pointer(&inputDesc)), 0, uintptr(unsafe.Pointer(&in.texture)),
	); err != nil {
		return capture.Failure("capture_readback_failed", "failed to create the region source texture", err)
	}
	if err := callHRESULTWith(
		frame.device, 7,
		uintptr(in.texture), 0, uintptr(unsafe.Pointer(&in.view)),
	); err != nil {
		return capture.Failure("capture_readback_failed", "failed to create the region shader resource view", err)
	}

	in.width, in.height = sourceWidth, sourceHeight
	return nil
}

func (in *shaderInput) copy(frame capturedFrame, sourceTexture unsafe.Pointer, rects []capture.PixelRegion) {
	dstY := 0
	for _, physical := range rects {
		sourceBox := d3d11Box{
			Left: uint32(physical.Left), Top: uint32(physical.Top), Front: 0,
			Right: uint32(physical.Left + physical.Width), Bottom: uint32(physical.Top + physical.Height), Back: 1,
		}
		syscall.SyscallN(
			comMethod(frame.context3D, 46), uintptr(frame.context3D),
			uintptr(in.texture), 0, 0, uintptr(dstY), 0,
			uintptr(sourceTexture), 0, uintptr(unsafe.Pointer(&sourceBox)),
		)

		dstY += physical.Height
	}
}

func (out *shaderOutput) open(frame capturedFrame, sourceWidth, sourceHeight, outputWidth, outputHeight int, video bool) error {
	outputDesc := texture2DDesc{
		Width: uint32(outputWidth), Height: uint32(outputHeight),
		MipLevels: 1, ArraySize: 1, Format: dxgiFormatR32Uint,
		SampleDesc: sampleDesc{Count: 1}, Usage: d3d11UsageDefault,
		BindFlags: d3d11BindUnorderedAccess,
	}
	if err := callHRESULTWith(
		frame.device, 5,
		uintptr(unsafe.Pointer(&outputDesc)), 0, uintptr(unsafe.Pointer(&out.texture)),
	); err != nil {
		return capture.Failure("capture_readback_failed", "failed to create the region output texture", err)
	}

	stagingDesc := outputDesc
	stagingDesc.Usage = d3d11UsageStaging
	stagingDesc.BindFlags = 0
	stagingDesc.CPUAccessFlags = d3d11CPUAccessRead
	if err := callHRESULTWith(
		frame.device, 5,
		uintptr(unsafe.Pointer(&stagingDesc)), 0, uintptr(unsafe.Pointer(&out.staging)),
	); err != nil {
		return capture.Failure("capture_readback_failed", "failed to create the region staging texture", err)
	}

	return out.bindShader(frame, sourceWidth, sourceHeight, outputWidth, outputHeight, video)
}

func (out *shaderOutput) openVideo(frame capturedFrame, width, height int, q *videoCopyQueue) error {
	if q == nil {
		return out.open(frame, frame.width, frame.height, width, height, true)
	}
	out.target = &videoCopyTarget{queue: q}
	if err := out.target.open(width, height, &out.texture); err != nil {
		return capture.Failure("capture_readback_failed", "failed to create the video COPY target", err)
	}
	return out.bindShader(frame, frame.width, frame.height, width, height, true)
}

func (out *shaderOutput) bindShader(frame capturedFrame, sourceWidth, sourceHeight, outputWidth, outputHeight int, video bool) error {
	if err := callHRESULTWith(
		frame.device, 8,
		uintptr(out.texture), 0, uintptr(unsafe.Pointer(&out.view)),
	); err != nil {
		return capture.Failure("capture_readback_failed", "failed to create the region unordered-access view", err)
	}

	white := float32(1)
	hdr := uint32(0)
	if frame.monitor.HDR {
		ratio := float32(frame.display.MaxLuminance / 80)
		white = ratio * ratio
		hdr = 1
	}
	constants := regionShaderConstants{
		SourceWidth: uint32(sourceWidth), SourceHeight: uint32(sourceHeight),
		OutputWidth: uint32(outputWidth), OutputHeight: uint32(outputHeight),
		WhiteSquared: white, HDR: hdr,
	}
	if video {
		constants.OutputMask = 0xff000000
	}
	constantDesc := bufferDesc{
		ByteWidth: uint32(unsafe.Sizeof(constants)), Usage: d3d11UsageDefault,
		BindFlags: d3d11BindConstantBuffer,
	}
	constantData := subresourceData{SystemMemory: unsafe.Pointer(&constants)}
	if err := callHRESULTWith(
		frame.device, 3,
		uintptr(unsafe.Pointer(&constantDesc)), uintptr(unsafe.Pointer(&constantData)),
		uintptr(unsafe.Pointer(&out.constants)),
	); err != nil {
		return capture.Failure("capture_region_shader_failed", "failed to create the region shader constants", err)
	}

	out.width, out.height = outputWidth, outputHeight
	return nil
}

func (out *shaderOutput) dispatch(frame capturedFrame, in *shaderInput, shader unsafe.Pointer) {
	outputWidth, outputHeight := out.width, out.height
	syscall.SyscallN(comMethod(frame.context3D, 67), uintptr(frame.context3D), 0, 1, uintptr(unsafe.Pointer(&in.view)))
	syscall.SyscallN(comMethod(frame.context3D, 68), uintptr(frame.context3D), 0, 1, uintptr(unsafe.Pointer(&out.view)), 0)
	syscall.SyscallN(comMethod(frame.context3D, 69), uintptr(frame.context3D), uintptr(shader), 0, 0)
	syscall.SyscallN(comMethod(frame.context3D, 71), uintptr(frame.context3D), 0, 1, uintptr(unsafe.Pointer(&out.constants)))
	syscall.SyscallN(
		comMethod(frame.context3D, 41), uintptr(frame.context3D),
		uintptr((outputWidth+7)/8), uintptr((outputHeight+7)/8), 1,
	)
	var nullView unsafe.Pointer
	syscall.SyscallN(comMethod(frame.context3D, 67), uintptr(frame.context3D), 0, 1, uintptr(unsafe.Pointer(&nullView)))
	syscall.SyscallN(comMethod(frame.context3D, 68), uintptr(frame.context3D), 0, 1, uintptr(unsafe.Pointer(&nullView)), 0)
	syscall.SyscallN(comMethod(frame.context3D, 69), uintptr(frame.context3D), 0, 0, 0)

	if out.staging != nil {
		syscall.SyscallN(comMethod(frame.context3D, 47), uintptr(frame.context3D), uintptr(out.staging), uintptr(out.texture))
	}
}

func (out *shaderOutput) read(frame capturedFrame, consume func([]byte, int)) error {
	if out.target != nil {
		return out.target.read(consume)
	}
	outputWidth, outputHeight := out.width, out.height
	var mapped mappedSubresource
	if err := callHRESULTWith(
		frame.context3D, 14,
		uintptr(out.staging), 0, 1, 0, uintptr(unsafe.Pointer(&mapped)),
	); err != nil {
		return capture.Failure("capture_readback_failed", "failed to map the region staging texture", err)
	}
	defer syscall.SyscallN(comMethod(frame.context3D, 15), uintptr(frame.context3D), uintptr(out.staging), 0)
	rowBytes := outputWidth * 4
	if mapped.Data == nil || int(mapped.RowPitch) < rowBytes {
		return capture.Failure("capture_readback_failed", fmt.Sprintf(
			"mapped region texture has an invalid row pitch (width=%d height=%d pitch=%d missingData=%t)",
			outputWidth, outputHeight, mapped.RowPitch, mapped.Data == nil), nil)
	}
	bufferSize := uint64(mapped.RowPitch) * uint64(outputHeight)
	if bufferSize > uint64(math.MaxInt) {
		return capture.Failure("capture_readback_failed", "mapped region texture is too large", nil)
	}
	raw := unsafe.Slice((*byte)(mapped.Data), int(bufferSize))

	consume(raw, int(mapped.RowPitch))
	return nil
}

// Copy the packed little-endian BGRX rows while the mapping is valid.
func (out *shaderOutput) video(frame capturedFrame, src *videocapture.Source) ([]byte, error) {
	var result []byte
	err := out.read(frame, func(raw []byte, pitch int) {
		t := time.Now()
		result = bottomUpVideo(raw, out.width, out.height, pitch)
		src.ConvertUs += time.Since(t).Microseconds()
	})
	return result, err
}

type videoSurfaces struct {
	busy           bool
	outputs        videoOutputs
	query          unsafe.Pointer
	serial         uint64
	in             shaderInput
	scaled, native shaderOutput
}

func (v *videoSurfaces) close() {
	release(v.query)
	v.native.close()
	v.scaled.close()
	v.in.close()
	*v = videoSurfaces{}
}

func (v *videoSurfaces) prepare(frame capturedFrame, q *videoCopyQueue) error {
	if v.in.width != frame.width || v.in.height != frame.height {
		v.close()
		if err := v.in.open(frame, frame.width, frame.height); err != nil {
			v.close()
			return err
		}
		if err := v.scaled.openVideo(frame, 1920, 1080, q); err != nil {
			v.close()
			return err
		}
	}
	if q == nil && v.query == nil {
		// D3D11_QUERY_EVENT, no flags.
		var desc [2]uint32
		if err := callHRESULTWith(frame.device, 24, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&v.query))); err != nil {
			return err
		}
	}
	return nil
}

func (v *videoSurfaces) dispatch(frame capturedFrame, shader unsafe.Pointer, tick videocapture.Tick, out *videocapture.Frame, q *videoCopyQueue) error {
	if err := v.prepare(frame, q); err != nil {
		return err
	}
	v.outputs = selectVideoOutputs(tick, frame.width, frame.height, out)
	if v.outputs.native && v.native.texture == nil {
		if err := v.native.openVideo(frame, frame.width, frame.height, q); err != nil {
			v.native.close()
			out.NativeError = err.Error()
			v.outputs.native = false
		}
	}
	if !v.outputs.scaled && !v.outputs.native {
		return nil // A native-only gap has no GPU work.
	}
	texture, err := openRegionSource(frame)
	if err != nil {
		return err
	}
	defer release(texture)
	v.in.copy(frame, texture, []capture.PixelRegion{{Width: frame.width, Height: frame.height}})
	if v.outputs.scaled {
		v.scaled.dispatch(frame, &v.in, shader)
	}
	if v.outputs.native {
		v.native.dispatch(frame, &v.in, shader)
	}
	return nil
}

func (v *videoSurfaces) submit(immediate unsafe.Pointer, q *videoCopyQueue) error {
	if q != nil {
		var scaled, native *videoCopyTarget
		if v.outputs.scaled {
			scaled = v.scaled.target
		}
		if v.outputs.native {
			native = v.native.target
		}
		value, err := q.submit(scaled, native)
		v.serial = value
		return err
	}
	// D3D11-only adapters use an event query after the staging copies.
	syscall.SyscallN(comMethod(immediate, 28), uintptr(immediate), uintptr(v.query))
	syscall.SyscallN(comMethod(immediate, 111), uintptr(immediate))
	return nil
}

func (v *videoSurfaces) ready(immediate unsafe.Pointer, q *videoCopyQueue) (bool, error) {
	if q != nil {
		return q.complete(v.serial)
	}
	hr, _, _ := syscall.SyscallN(comMethod(immediate, 29), uintptr(immediate), uintptr(v.query), 0, 0, 1)
	if err := checkHRESULT(hr, "ID3D11DeviceContext.GetData"); err != nil {
		return false, err
	}
	return uint32(hr) == 0, nil
}

func (v *videoSurfaces) collect(immediate unsafe.Pointer, out *videocapture.Frame) error {
	frame := capturedFrame{context3D: immediate}
	src := out.Source
	if v.outputs.scaled {
		started := time.Now()
		var err error
		out.Pixels, err = v.scaled.video(frame, src)
		src.ScaleMapUs = time.Since(started).Microseconds()
		if err != nil {
			return err
		}
	}
	if v.outputs.shared {
		out.NativePixels = out.Pixels
	} else if v.outputs.native {
		started := time.Now()
		var err error
		out.NativePixels, err = v.native.video(frame, src)
		src.NativeMapUs = time.Since(started).Microseconds()
		if err != nil {
			out.NativeError = err.Error()
		}
	}
	return nil
}
