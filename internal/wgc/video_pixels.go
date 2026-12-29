package wgc

import (
	"errors"
	"math"

	"github.com/qoli/WindowsAgent/internal/videocapture"
)

// D3D12 may omit trailing padding in the last row. Only expose bytes
// through the last real pixel, even if the allocation includes padding.
func videoReadbackSpan(width, height int, pitch uint32, total uint64) (int, error) {
	if width <= 0 || height <= 0 || width > videocapture.MaxNativePixels/height {
		return 0, errors.New("invalid video readback dimensions")
	}
	row := uint64(width) * 4
	stride := uint64(pitch)
	span := uint64(height-1)*stride + row
	// GetCopyableFootprints aligns an R32_UINT row to
	// D3D12_TEXTURE_DATA_PITCH_ALIGNMENT bytes.
	const alignment = 256
	if stride != (row+alignment-1)&^(alignment-1) || total < span || total > uint64(height)*stride || total > math.MaxInt {
		return 0, errors.New("invalid D3D12 video readback layout")
	}
	return int(span), nil
}

// The result is owned by downstream readers. No mapped GPU memory escapes.
func bottomUpVideo(raw []byte, width, height, pitch int) []byte {
	row := width * 4
	result := make([]byte, row*height)
	for y := 0; y < height; y++ {
		offset := (height - 1 - y) * row
		copy(result[offset:offset+row], raw[y*pitch:y*pitch+row])
	}
	return result
}

// Keep the selected projections with the surface until collection. A 1080p
// live frame can share the immutable recording pixels without a second copy.
type videoOutputs struct {
	scaled, native, shared bool
}

func selectVideoOutputs(tick videocapture.Tick, width, height int, frame *videocapture.Frame) videoOutputs {
	outputs := videoOutputs{scaled: tick.NeedsVideo()}
	if !tick.Live || frame.NativeError != "" {
		return outputs
	}
	switch {
	case width == 1920 && height == 1080:
		outputs.scaled, outputs.shared = true, true
	case width <= 0 || height <= 0 || width > videocapture.MaxNativePixels/height:
		frame.NativeError = "native frame exceeds the Evidence live pixel budget"
	default:
		outputs.native = true
	}
	return outputs
}
