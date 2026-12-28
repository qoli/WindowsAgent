package screenosd

import (
	"image"
	"slices"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/osdxml"
	"github.com/qoli/WindowsAgent/internal/regionbatch"
)

const (
	patchesPerTarget = 3
	minContrast      = 14
	minSamePercent   = 78
)

// Targets keeps only small patches of the verified reference. The same
// regions are used on every check. No live pixels are retained.
type Targets struct {
	size   image.Point
	req    capture.RegionRequest
	pixels []uint32
}

func (t *Targets) Request() capture.RegionRequest {
	req := t.req
	req.Regions = slices.Clone(req.Regions)
	return req
}

// PlanTargets chooses where to look using only the original image. The
// coordinate system is the same 16:9 reference viewport used by WGC.
func PlanTargets(tags []osdxml.Tag, original image.Image) *Targets {
	if original == nil || original.Bounds().Min != (image.Point{}) || len(tags) == 0 || len(tags) > 3 {
		return nil
	}
	size := original.Bounds().Size()
	if size.X <= 0 || size.X > 16384 || size.Y <= 0 || size.Y > 16384 || size.X*9 != size.Y*16 {
		return nil
	}
	req := capture.RegionRequest{Sampling: capture.SamplingNative, MaxPixels: regionbatch.MaxPixels}
	viewport := image.Rect(0, 0, capture.ReferenceWidth, capture.ReferenceHeight)
	for _, tag := range tags {
		if len(tag.Box) != 4 || slices.Min(tag.Box) < 0 || slices.Max(tag.Box) > 1000 {
			return nil
		}
		box := tag.Rect(viewport.Size())
		if box.Empty() || !box.In(viewport) {
			return nil
		}
		req.Regions = append(req.Regions, choosePatches(original, box)...)
	}
	plan, err := regionbatch.Map(req, size.X, size.Y)
	if err != nil {
		return nil
	}
	t := &Targets{size: size, req: req, pixels: make([]uint32, 0, plan.Pixels)}
	for _, p := range plan.Regions {
		for y := p.Top; y < p.Top+p.Height; y++ {
			for x := p.Left; x < p.Left+p.Width; x++ {
				t.pixels = append(t.pixels, rgbAt(original, x, y))
			}
		}
	}
	return t
}

func rgbAt(img image.Image, x, y int) uint32 {
	// Decode JPEG samples without boxing a color.Color per native pixel.
	if src, ok := img.(image.RGBA64Image); ok {
		c := src.RGBA64At(x, y)
		return uint32(c.R>>8)<<16 | uint32(c.G>>8)<<8 | uint32(c.B>>8)
	}
	r, g, b, _ := img.At(x, y).RGBA()
	return (r>>8)<<16 | (g>>8)<<8 | (b >> 8)
}

func brightness(rgb uint32) int {
	return int((rgb>>16&255)+(rgb>>8&255)+(rgb&255)) / 3
}

// Measure contrast on the mapped native grid. Sampling only the 1920x1080
// grid would skip thin strokes on high-density displays.
func detailScore(img image.Image, area image.Rectangle) int {
	sz := img.Bounds().Size()
	_, p, err := capture.MapReferenceRegion(sz.X, sz.Y, asRegion(area))
	if err != nil {
		return 0
	}
	above := make([]int, p.Width)
	horiz, vert := 0, 0
	for y := 0; y < p.Height; y++ {
		left := 0
		for x := 0; x < p.Width; x++ {
			v := brightness(rgbAt(img, p.Left+x, p.Top+y))
			if x > 0 && abs(v-left) > minContrast {
				horiz++
			}
			if y > 0 && abs(v-above[x]) > minContrast {
				vert++
			}
			left, above[x] = v, v
		}
	}
	// Prefer glyphs and corners over long uniform borders.
	return 1 + (horiz+vert+2*min(horiz, vert))*1000/(p.Width*p.Height)
}

func asRegion(r image.Rectangle) capture.ReferenceRegion {
	return capture.ReferenceRegion{X: r.Min.X, Y: r.Min.Y, Width: r.Dx(), Height: r.Dy()}
}

// Use an even number of intervals so the center and both ends are sampled.
// Cover the box without gaps, limiting overlap for large targets.
func patchIntervals(span, width, limit int) int {
	gaps := (span + width - 1) / width
	return 2 * max((gaps+1)/2, min(limit, gaps))
}

// A wide field may have detail only around a short word. Prefer separate
// parts of that word to repeated observations of the same pixels.
func choosePatches(img image.Image, box image.Rectangle) []capture.ReferenceRegion {
	// Leave room to inspect different parts of even one short glyph.
	w, h := min(28, max(1, 2*box.Dx()/3)), min(20, max(1, 2*box.Dy()/3))
	dx, dy := box.Dx()-w, box.Dy()-h
	nx, ny := patchIntervals(dx, w, 8), patchIntervals(dy, h, 6)
	type candidate struct {
		area  image.Rectangle
		score int
	}
	candidates := make([]candidate, 0, (nx+1)*(ny+1))
	for j := 0; j <= ny; j++ {
		for i := 0; i <= nx; i++ {
			x, y := box.Min.X+dx*i/max(1, nx), box.Min.Y+dy*j/max(1, ny)
			r := image.Rect(x, y, x+w, y+h)
			candidates = append(candidates, candidate{r, detailScore(img, r)})
		}
	}
	out := make([]capture.ReferenceRegion, 0, patchesPerTarget)
	for range patchesPerTarget {
		best, score := image.Rectangle{}, -1
		for _, c := range candidates {
			if c.score > score {
				best, score = c.area, c.score
			}
		}
		out = append(out, asRegion(best))
		for k, c := range candidates {
			overlap := c.area.Intersect(best)
			uncovered := w*h - overlap.Dx()*overlap.Dy()
			candidates[k].score = (c.score*uncovered + w*h - 1) / (w * h)
		}
	}
	return out
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// Match checks each mark independently. At least two patches must still
// agree in the same live frame at the same offset. Allow one native pixel
// of rasterization jitter, never a search for the target elsewhere.
func (t *Targets) Match(live capture.RegionResult) []bool {
	if t == nil || t.size != image.Pt(live.FrameWidth, live.FrameHeight) || regionbatch.Verify(t.req, live) != nil {
		return nil
	}
	passed := make([]bool, len(t.req.Regions)/patchesPerTarget)
	at := 0
	for i := range passed {
		regions := live.PhysicalRegions[i*patchesPerTarget:][:patchesPerTarget]
		start := at
		for _, r := range regions {
			at += r.Width * r.Height
		}
		for _, offset := range [...]image.Point{{}, {-1, 0}, {1, 0}, {0, -1}, {0, 1}, {-1, -1}, {1, -1}, {-1, 1}, {1, 1}} {
			matches, pos := 0, start
			for _, r := range regions {
				end := pos + r.Width*r.Height
				if matchPatch(t.pixels[pos:end], live.Pixels[pos:end], r.Width, r.Height, offset) {
					matches++
				}
				pos = end
			}
			if matches >= 2 {
				passed[i] = true
				break
			}
		}
	}
	return passed
}

func matchPatch(ref, live []uint32, w, h int, offset image.Point) bool {
	x0, y0 := max(0, -offset.X), max(0, -offset.Y)
	x1, y1 := min(w, w-offset.X), min(h, h-offset.Y)
	count := (x1 - x0) * (y1 - y0)
	if count*100 < w*h*minSamePercent {
		return false
	}
	same, edges, kept := 0, 0, 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := y*w + x
			j := i + offset.Y*w + offset.X
			a, b := ref[i], live[j]
			dr := int(a>>16&255) - int(b>>16&255)
			dg := int(a>>8&255) - int(b>>8&255)
			db := int(a&255) - int(b&255)
			if dr*dr+dg*dg+db*db <= 45*45 {
				same++
			}
			// Matching the empty background around erased text is insufficient.
			// Compare signed horizontal and vertical edges at the same locations.
			edge := func(stride int) {
				d := brightness(a) - brightness(ref[i-stride])
				if abs(d) > minContrast {
					edges++
					v := brightness(b) - brightness(live[j-stride])
					if d*v > 0 && abs(v)*2 >= abs(d) {
						kept++
					}
				}
			}
			if x > x0 {
				edge(1)
			}
			if y > y0 {
				edge(w)
			}
		}
	}
	return same*100 >= w*h*minSamePercent && edges*100 >= count && kept*2 >= edges
}
