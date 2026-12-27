// Package screenosd draws display-only scenes and verifies visual targets.
// It does not select applications or own a conversation or input channel.
package screenosd

import (
	"image"
	"strings"
	"unicode"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/osdxml"
	"github.com/qoli/WindowsAgent/internal/regionbatch"
)

// Prefer the model's chosen origin. When necessary move only the annotation
// furniture, leaving the target coordinates untouched.
func place(screen, size image.Point, preferred []image.Point, avoid []image.Rectangle, margin int) image.Rectangle {
	bestScore := int(^uint(0) >> 1)
	var best image.Rectangle
	for _, point := range preferred {
		x := max(margin, min(point.X, screen.X-margin-size.X))
		y := max(margin, min(point.Y, screen.Y-margin-size.Y))
		box := image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x+size.X, y+size.Y)}
		score := 0
		for _, other := range avoid {
			overlap := box.Intersect(other.Inset(-margin / 2))
			score += overlap.Dx() * overlap.Dy()
		}
		if score < bestScore {
			best, bestScore = box, score
		}
		if score == 0 {
			break
		}
	}
	return best
}
func cardBounds(a osdxml.Layout, screen, size image.Point, margin int) image.Rectangle {
	x, y := screen.X-size.X-margin, screen.Y-size.Y-margin
	left := image.Pt(margin, screen.Y*82/1000)
	preferred := []image.Point{image.Pt(a.Position[0]*screen.X/1000, a.Position[1]*screen.Y/1000), left, {x, left.Y}, {margin, y}, {x, y}, {x / 2, margin}, {x / 2, y}}
	var avoid []image.Rectangle
	for _, tag := range a.Tags {
		avoid = append(avoid, tag.Bounds(screen))
	}
	return place(screen, size, preferred, avoid, margin)
}

// Observe three small patches along each target. Never retain the confirmation
// pixels or send them to the Mac. Outside the WGC reference viewport suppress
// marks, since a different coordinate mapping would be ambiguous.
func TagRequest(tags []osdxml.Tag, screen image.Point) (capture.RegionRequest, bool) {
	req := capture.RegionRequest{Sampling: capture.SamplingNative, MaxPixels: regionbatch.MaxPixels}
	if screen.X*9 != screen.Y*16 || len(tags) < 1 || len(tags) > 3 {
		return req, false
	}
	for _, t := range tags {
		box := t.Rect(image.Pt(1920, 1080))
		w, h := min(28, box.Dx()), min(20, box.Dy())
		for _, k := range []int{1, 3, 5} {
			x, y := 3, 3
			if box.Dx() >= box.Dy() {
				x = k
			} else {
				y = k
			}
			req.Regions = append(req.Regions, capture.ReferenceRegion{
				X: box.Min.X + (box.Dx()-w)*x/6, Y: box.Min.Y + (box.Dy()-h)*y/6, Width: w, Height: h})
		}
	}
	_, err := regionbatch.Map(req, screen.X, screen.Y)
	return req, err == nil
}

func MatchTags(original image.Image, req capture.RegionRequest, live capture.RegionResult) []bool {
	if original.Bounds().Size() != image.Pt(live.FrameWidth, live.FrameHeight) || regionbatch.Verify(req, live) != nil || len(req.Regions)%3 != 0 {
		return nil
	}
	passed := make([]bool, len(req.Regions)/3)
	pixels := live.Pixels
	matches := 0
	for i, area := range live.PhysicalRegions {
		same, detail := 0, 0
		var last int
		for y := area.Top; y < area.Top+area.Height; y++ {
			for x := area.Left; x < area.Left+area.Width; x++ {
				r, g, b, _ := original.At(x, y).RGBA()
				rgb := pixels[0]
				pixels = pixels[1:]
				dr := int(r>>8) - int(rgb>>16&255)
				dg := int(g>>8) - int(rgb>>8&255)
				db := int(b>>8) - int(rgb&255)
				if dr*dr+dg*dg+db*db <= 45*45 {
					same++
				}
				luma := int((r + g + b) / 3 >> 8)
				if x > area.Left && (luma-last > 14 || last-luma > 14) {
					detail++
				}
				last = luma
			}
		}
		// Uniform background doesn't localize an object, even if its color matches.
		if same*100 >= area.Width*area.Height*78 && detail*100 >= area.Width*area.Height {
			matches++
		}
		if i%3 == 2 {
			passed[i/3] = matches >= 2
			matches = 0
		}
	}
	return passed
}

// Wrap by measured glyph width. Keep a short Latin word or a number and its
// suffix together when possible. CJK text needs no whitespace to break.
func wrap(text string, width, limit int, measure func(string) int) []string {
	var lines []string
	for text != "" {
		r := []rune(text)
		n := len(r)
		if measure(text) > width {
			n = max(1, searchWidth(r, width, measure))
			if len(lines)+1 == limit {
				for n > 0 && measure(string(r[:n])+"…") > width {
					n--
				}
				return append(lines, strings.TrimSpace(string(r[:n]))+"…")
			}
			word := func(r rune) bool {
				return r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("+.-%/", r))
			}
			if n < len(r) && word(r[n]) {
				k := n
				for k > 0 && word(r[k-1]) {
					k--
				}
				if k > n/2 {
					n = k
				}
			}
			if n > 1 && n < len(r) && strings.ContainsRune("。，、？！：；）」】,.:!?", r[n]) {
				n--
			}
		}
		lines = append(lines, strings.TrimSpace(string(r[:n])))
		text = strings.TrimSpace(string(r[n:]))
	}
	return lines
}

func searchWidth(r []rune, width int, measure func(string) int) int {
	lo, hi := 0, len(r)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if measure(string(r[:mid])) <= width {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}
