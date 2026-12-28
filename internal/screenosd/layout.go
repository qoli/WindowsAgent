// Package screenosd draws display-only scenes and verifies visual targets.
// It does not select applications or own a conversation or input channel.
package screenosd

import (
	"fmt"
	"image"
	"strings"
	"unicode"

	"github.com/qoli/WindowsAgent/internal/osdxml"
)

type Layer struct {
	Layout         osdxml.Layout
	Marks          []bool
	Note           string
	ListUnverified bool
}

// A checked but unplaced label can still help the reader interpret the
// original image. Never imply that it points to the current screen.
func (l Layer) referenceCaption() string {
	if !l.ListUnverified || len(l.Marks) != len(l.Layout.Tags) {
		return ""
	}
	var labels []string
	for i, visible := range l.Marks {
		if !visible {
			labels = append(labels, fmt.Sprintf("%d. %s", i+1, strings.TrimSpace(l.Layout.Tags[i].Label)))
		}
	}
	if len(labels) == 0 {
		return ""
	}
	return "原圖標籤　" + strings.Join(labels, "　")
}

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
