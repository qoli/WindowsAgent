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

// changed is only a veto. Even exact pixel equality does not establish
// progress. Compare all native BGR channels, excluding the unused X byte.
// Every pixel belongs to one 16x16 cell. Adjacent 2x2 cell sums give
// overlapping 32x32 checks without repeatedly scanning the entire screen.
func changed(a, b *evidencereader.Sample, point *Point, motion *Rect) bool {
	w, h := a.Width, a.Height
	if b.Width != w || b.Height != h || a.Invalid != b.Invalid || a.RunID != b.RunID || a.ReaderID != b.ReaderID || b.Sequence < a.Sequence {
		return true
	}
	select {
	case <-a.Invalid:
		return true
	default:
	}
	if a.SHA256 == b.SHA256 {
		return false
	}
	if len(a.Pixels) != 4*w*h || len(b.Pixels) != 4*w*h {
		return true
	}
	var target Rect
	allowMotion := motion != nil
	if point != nil {
		target = Rect{max(point.X-36, 0), max(point.Y-18, 0), min(point.X+36, w), min(point.Y+18, h)}
		if allowMotion && target.intersects(*motion) {
			allowMotion = false
		}
	}
	cols, rows := (w+15)/16, (h+15)/16
	tiles := make([]uint16, (cols+1)*(rows+1))
	global, local := 0, 0
	for y := 0; y < h; y++ {
		start := (h - 1 - y) * w * 4
		left, right := a.Pixels[start:start+4*w], b.Pixels[start:start+4*w]
		if bytes.Equal(left, right) {
			continue
		}
		for x := 0; x < w; x++ {
			i := 4 * x
			delta := max(distance(int(left[i]), int(right[i])), distance(int(left[i+1]), int(right[i+1])), distance(int(left[i+2]), int(right[i+2])))
			if delta == 0 {
				continue
			}
			p := Point{x, y}
			if allowMotion && !motion.contains(p) {
				allowMotion = false
			}
			if delta >= 19 {
				global++
				if global*1000 > w*h*8 {
					return true
				}
				if point != nil && target.contains(p) {
					local++
				}
			}
			if delta >= 61 {
				tiles[y/16*(cols+1)+x/16]++
			}
		}
	}
	if local*1000 > (target.Right-target.Left)*(target.Bottom-target.Top)*38 {
		return true
	}
	if allowMotion {
		return false
	}
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			i := y*(cols+1) + x
			if tiles[i]+tiles[i+1]+tiles[i+cols+1]+tiles[i+cols+2] >= 9 {
				return true
			}
		}
	}
	return false
}
