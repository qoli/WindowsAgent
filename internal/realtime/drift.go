package realtime

import (
	"bytes"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
)

func distance(a, b int) int {
	if a < b {
		return b - a
	}
	return a - b
}

// Frame identity is mandatory even when the pixels are identical. The
// reader revokes the shared binding on every foreground transition.
func compareBinding(a, b *evidencereader.Sample) error {
	if a.Invalid != b.Invalid {
		return ErrSuperseded
	}
	select {
	case <-a.Invalid:
		return ErrSuperseded
	default:
	}
	if a.Source == nil || b.Source == nil || a.Source.Epoch != b.Source.Epoch ||
		a.Width != b.Width || a.Height != b.Height || a.RunID != b.RunID ||
		a.ReaderID != b.ReaderID || b.Sequence < a.Sequence ||
		len(a.Pixels) != 4*a.Width*a.Height || len(b.Pixels) != len(a.Pixels) {
		return ErrFrame
	}
	return nil
}

// Keep the old scene thresholds as diagnostics. Neither global animation
// nor a distant glyph says whether a particular input is still valid.
type sceneDrift struct {
	Global bool `json:"global"`
	Tile   bool `json:"tile"`
}

func pixelDelta(a, b []byte) int {
	return max(distance(int(a[0]), int(b[0])), distance(int(a[1]), int(b[1])), distance(int(a[2]), int(b[2])))
}

// Samples have already passed compareBinding. Compare only the proposed
// click neighborhood in native bottom-up BGRX, once at the last write boundary.
func targetChanged(a, b *evidencereader.Sample, point Point) bool {
	if a.SHA256 == b.SHA256 {
		return false
	}
	w, h := a.Width, a.Height
	left, right := max(point.X-36, 0), min(point.X+36, w)
	top, bottom := max(point.Y-18, 0), min(point.Y+18, h)
	count := 0
	for y := top; y < bottom; y++ {
		for x := left; x < right; x++ {
			i := 4 * ((h-1-y)*w + x)
			if pixelDelta(a.Pixels[i:], b.Pixels[i:]) >= 19 {
				count++
			}
		}
	}
	return count*1000 > (right-left)*(bottom-top)*38
}

func sceneDiagnostics(a, b *evidencereader.Sample, motion *Rect) sceneDrift {
	var result sceneDrift
	if a.SHA256 == b.SHA256 {
		return result
	}
	w, h := a.Width, a.Height
	allowMotion := motion != nil
	cols, rows := (w+15)/16, (h+15)/16
	tiles := make([]uint16, (cols+1)*(rows+1))
	global := 0
	for y := 0; y < h; y++ {
		start := (h - 1 - y) * w * 4
		left, right := a.Pixels[start:start+4*w], b.Pixels[start:start+4*w]
		if bytes.Equal(left, right) {
			continue
		}
		for x := 0; x < w; x++ {
			i := 4 * x
			delta := pixelDelta(left[i:], right[i:])
			if delta == 0 {
				continue
			}
			p := Point{x, y}
			if allowMotion && !motion.contains(p) {
				allowMotion = false
			}
			if delta >= 19 {
				global++
			}
			if delta >= 61 {
				tiles[y/16*(cols+1)+x/16]++
			}
		}
	}
	result.Global = global*1000 > w*h*8
	if allowMotion {
		return result
	}
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			i := y*(cols+1) + x
			if tiles[i]+tiles[i+1]+tiles[i+cols+1]+tiles[i+cols+2] >= 9 {
				result.Tile = true
				return result
			}
		}
	}
	return result
}
