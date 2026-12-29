//go:build windows && amd64

package wgc

import (
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/pixels"
	"github.com/qoli/WindowsAgent/internal/regionbatch"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

// Use the actual D3D device with generated pixels. This test never creates
// a WGC capture session, reads desktop contents, or touches foreground input.
func TestD3DRegionTexture(t *testing.T) {
	withSyntheticTexture(t, func(ctx context.Context, src syntheticTexture) error {
		return testSyntheticRegions(ctx, src.frame, src.texture, src.shader, src.ref)
	})
}

type syntheticTexture struct {
	frame                    capturedFrame
	adapter, texture, shader unsafe.Pointer
	ref                      *image.NRGBA
}

type textureTest func(context.Context, syntheticTexture) error

func withSyntheticTexture(t *testing.T, test textureTest) {
	t.Helper()
	if os.Getenv("WINDOWS_AGENT_D3D_REGION_TEST") != "1" {
		t.Skip("set WINDOWS_AGENT_D3D_REGION_TEST=1 on a Windows graphics device")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	_, err := onWinRTThread(ctx, func() (struct{}, error) {
		target, err := findPrimaryDisplay()
		if err != nil {
			return struct{}{}, err
		}
		defer release(target.adapter)
		device, immediate, winRT, err := createD3DDevice(target.adapter)
		if err != nil {
			return struct{}{}, err
		}
		defer release(device)
		defer release(immediate)
		defer release(winRT)
		shader, err := createRegionComputeShader(device)
		if err != nil {
			return struct{}{}, err
		}
		defer release(shader)
		for _, hdr := range []bool{false, true} {
			frame := capturedFrame{device: device, context3D: immediate, width: 1024, height: 128}
			frame.monitor.HDR = hdr
			frame.display.MaxLuminance = 800
			if err := testSyntheticTexture(ctx, frame, target.adapter, shader, test); err != nil {
				return struct{}{}, fmt.Errorf("HDR=%t: %w", hdr, err)
			}
		}
		return struct{}{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func testSyntheticTexture(ctx context.Context, frame capturedFrame, adapter, shader unsafe.Pointer, test textureTest) error {
	w, h := frame.width, frame.height
	stride := w * 4
	frame.pixelFormat = dxgiFormatB8G8R8A8UNorm
	if frame.monitor.HDR {
		frame.pixelFormat = dxgiFormatR16G16B16A16Float
		stride *= 2
	}
	src := make([]byte, stride*h)
	half := [...]uint16{0, 0x3000, 0x3400, 0x3800, 0x3c00, 0x4000, 0x4400}
	for y := range h {
		for x := range w {
			if frame.monitor.HDR {
				p := src[y*stride+x*8:]
				binary.LittleEndian.PutUint16(p, half[x%7])
				binary.LittleEndian.PutUint16(p[2:], half[y%7])
				binary.LittleEndian.PutUint16(p[4:], half[(x+y*3)%7])
				binary.LittleEndian.PutUint16(p[6:], 0x3c00)
			} else {
				p := src[y*stride+x*4:]
				p[0], p[1], p[2], p[3] = byte(x), byte(y), byte(x/4+y*3), 255
			}
		}
	}
	var ref *image.NRGBA
	var err error
	if frame.monitor.HDR {
		ref, err = pixels.RGBA16FToToneMappedNRGBA(src, w, h, stride, float64(frame.display.MaxLuminance))
	} else {
		ref, err = pixels.BGRA8ToNRGBA(src, w, h, stride)
	}
	if err != nil {
		return err
	}
	desc := texture2DDesc{Width: uint32(w), Height: uint32(h), MipLevels: 1, ArraySize: 1,
		SampleDesc: sampleDesc{Count: 1}, Format: frame.pixelFormat, Usage: d3d11UsageDefault}
	data := subresourceData{SystemMemory: unsafe.Pointer(&src[0]), SystemMemoryPitch: uint32(stride)}
	var texture unsafe.Pointer
	if err = callHRESULTWith(frame.device, 5, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&texture))); err != nil {
		return err
	}
	defer release(texture)
	return test(ctx, syntheticTexture{frame: frame, adapter: adapter, texture: texture, shader: shader, ref: ref})
}

func testSyntheticRegions(ctx context.Context, frame capturedFrame, texture, shader unsafe.Pointer, ref *image.NRGBA) error {
	if err := checkVideoPixels(frame, texture, shader, ref); err != nil {
		return err
	}

	// Uneven widths and gaps exercise the device row pitch and copy ordering.
	var plan regionbatch.Plan
	for i := range regionbatch.MaxRegions {
		r := capture.PixelRegion{Left: 11 * i, Top: 120 - i*7, Width: 767, Height: 5}
		if i == 0 || i == regionbatch.MaxRegions-1 {
			r = capture.PixelRegion{Left: i, Top: i, Width: 33, Height: 64}
		}
		plan.Regions = append(plan.Regions, r)
		plan.Pixels += r.Width * r.Height
	}
	want := make([]uint32, 0, plan.Pixels)
	for _, r := range plan.Regions {
		for y := range r.Height {
			for x := range r.Width {
				c := ref.NRGBAAt(r.Left+x, r.Top+y)
				want = append(want, uint32(c.R)<<16|uint32(c.G)<<8|uint32(c.B))
			}
		}
	}
	for pass := range 256 {
		if pass%16 == 0 {
			runtime.GC()
		}
		got, err := plan.Read(ctx, func(regions []capture.PixelRegion, width, height int) ([]uint32, error) {
			return readStackedPixels(frame, texture, regions, width, height, width, height, shader)
		})
		if err != nil {
			return fmt.Errorf("pass %d: %w", pass, err)
		}
		for i, rgb := range want {
			if got[i] != rgb {
				return fmt.Errorf("pass %d pixel %d: got %#06x, want %#06x", pass, i, got[i], rgb)
			}
		}
	}
	return nil
}

func checkVideoPixels(frame capturedFrame, texture, shader unsafe.Pointer, ref *image.NRGBA) error {
	w, h := frame.width, frame.height
	var in shaderInput
	var out shaderOutput
	defer in.close()
	defer out.close()
	if err := in.open(frame, w, h); err != nil {
		return err
	}
	if err := out.open(frame, w, h, w, h, true); err != nil {
		return err
	}
	in.copy(frame, texture, []capture.PixelRegion{{Width: w, Height: h}})
	out.dispatch(frame, &in, shader)
	data, err := out.video(frame, &videocapture.Source{})
	if err != nil {
		return err
	}
	for y := range h {
		for x := range w {
			c := ref.NRGBAAt(x, y)
			want := uint32(c.B) | uint32(c.G)<<8 | uint32(c.R)<<16 | 0xff000000
			offset := ((h-1-y)*w + x) * 4
			if got := binary.LittleEndian.Uint32(data[offset:]); got != want {
				return fmt.Errorf("video pixel (%d,%d): got %#08x, want %#08x", x, y, got, want)
			}
		}
	}
	return nil
}
