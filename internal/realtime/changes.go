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

// Compare only samples that passed compareBinding. No field in this
// diagnostic is a dispatch condition. The digest includes BGRX padding,
// whereas the scene and endpoint comparisons use only visible channels.
type screenChanges struct {
	DigestChanged bool  `json:"digestChanged"`
	Global        bool  `json:"global"`
	Tile          bool  `json:"tile"`
	Target        *bool `json:"target,omitempty"`
	Destination   *bool `json:"destination,omitempty"`
}

func pixelDelta(a, b []byte) int {
	return max(distance(int(a[0]), int(b[0])), distance(int(a[1]), int(b[1])), distance(int(a[2]), int(b[2])))
}

// The 72x36 neighborhood is clipped to the bottom-up BGRX image.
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

func measureChanges(a, b *evidencereader.Sample, proposal Proposal) screenChanges {
	result := screenChanges{DigestChanged: a.SHA256 != b.SHA256}
	if proposal.Op.Pointer() {
		changed := targetChanged(a, b, proposal.Point)
		result.Target = &changed
	}
	if proposal.Op == Drag {
		changed := targetChanged(a, b, proposal.To)
		result.Destination = &changed
	}
	if !result.DigestChanged {
		return result
	}
	w, h := a.Width, a.Height
	// Combine adjacent 16x16 bins into overlapping 32x32 tiles so a
	// changed glyph straddling a boundary can still be recorded.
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
			if delta >= 19 {
				global++
			}
			if delta >= 61 {
				tiles[y/16*(cols+1)+x/16]++
			}
		}
	}
	result.Global = global*1000 > w*h*8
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
