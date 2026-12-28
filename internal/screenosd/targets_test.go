package screenosd

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"slices"
	"testing"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/osdxml"
	"github.com/qoli/WindowsAgent/internal/regionbatch"
)

// Materialize exactly the pixels in the WGC batch, in native row-major RGB.
func targetPixels(t *testing.T, req capture.RegionRequest, screen image.Image, shift image.Point) capture.RegionResult {
	t.Helper()
	size := screen.Bounds().Size()
	plan, err := regionbatch.Map(req, size.X, size.Y)
	check(t, err)
	live := capture.RegionResult{FrameWidth: size.X, FrameHeight: size.Y, PhysicalRegions: plan.Regions, Viewport: plan.Viewport}
	for _, p := range plan.Regions {
		for y := p.Top; y < p.Top+p.Height; y++ {
			for x := p.Left; x < p.Left+p.Width; x++ {
				r, g, b, _ := screen.At(x+shift.X, y+shift.Y).RGBA()
				live.Pixels = append(live.Pixels, (r>>8)<<16|(g>>8)<<8|(b>>8))
			}
		}
	}
	return live
}

func TestSparseTargets(t *testing.T) {
	// A wide search field with only a few central glyphs, a vertical label
	// near one end of its box, and a horizontal rule under the arrow tip.
	screen := image.Pt(2560, 1440)
	tags := []osdxml.Tag{
		{Box: []int{100, 100, 270, 140}},
		{Box: []int{400, 400, 445, 610}},
		{Arrow: true, Box: []int{600, 640, 770, 800}},
	}
	original := image.NewGray(image.Rectangle{Max: screen})
	for i, tag := range tags {
		r := tag.Rect(screen)
		c := r.Min.Add(r.Size().Div(2))
		switch i {
		case 0:
			for x := c.X - 29; x < c.X+31; x += 6 {
				draw.Draw(original, image.Rect(x, c.Y-10, x+2, c.Y+10), image.White, image.Point{}, draw.Src)
			}
		case 1:
			for y := r.Min.Y + 12; y < r.Min.Y+67; y += 7 {
				draw.Draw(original, image.Rect(c.X-12, y, c.X+12, y+3), image.White, image.Point{}, draw.Src)
			}
		case 2:
			draw.Draw(original, image.Rect(r.Min.X, c.Y-1, r.Max.X, c.Y+1), image.White, image.Point{}, draw.Src)
		}
	}
	var buf bytes.Buffer
	check(t, jpeg.Encode(&buf, original, &jpeg.Options{Quality: 90}))
	compressed, err := jpeg.Decode(&buf)
	check(t, err)
	plan := PlanTargets(tags, compressed)
	if plan == nil {
		t.Fatal("mapping")
	}
	for _, d := range []image.Point{{}, {1, -1}, {-1, 1}} {
		if got := plan.Match(targetPixels(t, plan.Request(), original, d)); !slices.Equal(got, []bool{true, true, true}) {
			t.Errorf("same targets at offset %v: %v", d, got)
		}
	}
	// Moving the contents away must not leave a label on the empty field.
	if got := plan.Match(targetPixels(t, plan.Request(), original, image.Pt(90, 90))); !slices.Equal(got, []bool{false, false, false}) {
		t.Fatalf("empty targets: %v", got)
	}
}

func TestErasedDetails(t *testing.T) {
	screen := image.Pt(1920, 1080)
	tags := []osdxml.Tag{{Box: []int{100, 100, 350, 150}}}
	original := image.NewGray(image.Rectangle{Max: screen})
	r := tags[0].Rect(screen)
	// Thin bright strokes occupy < 22% of any patch. An empty field
	// shares its background color but no longer contains the target.
	for x := r.Min.X; x < r.Max.X; x += 9 {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			original.SetGray(x, y, color.Gray{Y: 230})
		}
	}
	plan := PlanTargets(tags, original)
	for _, tc := range []struct {
		img      image.Image
		expected bool
	}{{original, true}, {image.NewGray(original.Bounds()), false}} {
		if got := plan.Match(targetPixels(t, plan.Request(), tc.img, image.Point{})); !slices.Equal(got, []bool{tc.expected}) {
			t.Errorf("got %v, expected %v", got, tc.expected)
		}
	}
}

func TestNativeDetail(t *testing.T) {
	// At 2x, a one-pixel line between reference-grid rows still matters.
	size := image.Pt(3840, 2160)
	original := image.NewGray(image.Rectangle{Max: size})
	tag := osdxml.Tag{Box: []int{200, 200, 385, 288}}
	box := tag.Rect(size)
	x, y := (box.Min.X+box.Max.X)/2, (box.Min.Y+box.Max.Y)/2|1
	draw.Draw(original, image.Rect(x-60, y, x+60, y+1), image.White, image.Point{}, draw.Src)
	plan := PlanTargets([]osdxml.Tag{tag}, original)
	if got := plan.Match(targetPixels(t, plan.Request(), original, image.Point{})); !slices.Equal(got, []bool{true}) {
		t.Fatal("native detail lost", got)
	}
}

func TestConsistentOffset(t *testing.T) {
	original := image.NewGray(image.Rect(0, 0, 1920, 1080))
	tag := osdxml.Tag{Box: []int{30, 150, 420, 185}}
	box := tag.Rect(original.Bounds().Size())
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			original.SetGray(x, y, color.Gray{Y: uint8(53*x + 83*y)})
		}
	}
	plan := PlanTargets([]osdxml.Tag{tag}, original)
	a := targetPixels(t, plan.Request(), original, image.Pt(1, 0))
	b := targetPixels(t, plan.Request(), original, image.Pt(-1, 0))
	if !plan.Match(a)[0] || !plan.Match(b)[0] {
		t.Fatal("one pixel tolerance")
	}
	r := a.PhysicalRegions[0]
	start := r.Width * r.Height
	r = a.PhysicalRegions[1]
	end := start + r.Width*r.Height
	copy(a.Pixels[start:end], b.Pixels[start:end])
	clear(a.Pixels[end:])
	if plan.Match(a)[0] {
		t.Fatal("different displacements must not vote together")
	}
}

func TestArrowOnlyUsesTip(t *testing.T) {
	size := image.Pt(1920, 1080)
	original := image.NewGray(image.Rectangle{Max: size})
	tag := osdxml.Tag{Arrow: true, Box: []int{400, 315, 999, 1000}}
	box := tag.Rect(size)
	for x := box.Min.X; x < box.Max.X; x += 4 {
		draw.Draw(original, image.Rect(x, box.Min.Y, x+2, box.Max.Y), image.White, image.Point{}, draw.Src)
	}
	plan := PlanTargets([]osdxml.Tag{tag}, original)
	for _, p := range plan.Request().Regions {
		if !image.Rect(p.X, p.Y, p.X+p.Width, p.Y+p.Height).In(box) {
			t.Fatal("sampled outside arrow tip", p)
		}
	}
	// A change under the shaft cannot hide a verified tip.
	draw.Draw(original, image.Rect(700, 300, 1400, 880), image.White, image.Point{}, draw.Src)
	if !plan.Match(targetPixels(t, plan.Request(), original, image.Point{}))[0] {
		t.Fatal("lost arrow")
	}
	draw.Draw(original, box, image.Black, image.Point{}, draw.Src)
	if plan.Match(targetPixels(t, plan.Request(), original, image.Point{}))[0] {
		t.Fatal("stale arrow")
	}
}

func TestVerifyMarksIndependently(t *testing.T) {
	screen := image.Pt(1920, 1080)
	tags := []osdxml.Tag{{Box: []int{10, 10, 120, 63}}, {Box: []int{700, 300, 790, 510}}, {Box: []int{930, 910, 1000, 1000}}}
	original := image.NewRGBA(image.Rectangle{Max: screen})
	for i, tag := range tags {
		box := tag.Rect(screen)
		for y := box.Min.Y; y < box.Max.Y; y++ {
			for x := box.Min.X; x < box.Max.X; x++ {
				v := uint8(32)
				if x%2 == 0 && i < 2 {
					v = 180
				}
				original.SetRGBA(x, y, color.RGBA{R: v, G: 128, B: 50, A: 255})
			}
		}
	}
	targets := PlanTargets(tags, original)
	if targets == nil || len(targets.Request().Regions) != 9 {
		t.Fatal("mapping")
	}
	if PlanTargets(tags, image.NewGray(image.Rect(0, 0, 1920, 1200))) != nil {
		t.Fatal("ambiguous viewport")
	}
	live := targetPixels(t, targets.Request(), original, image.Point{})
	offset := 0
	for i, r := range live.PhysicalRegions {
		end := offset + r.Width*r.Height
		if i == 1 || i == 3 || i == 5 {
			clear(live.Pixels[offset:end])
		}
		offset = end
	}
	if result := targets.Match(live); !slices.Equal(result, []bool{true, false, false}) {
		t.Fatal("expected one stable, one changed, one empty", result)
	}
	truncated := live
	truncated.Pixels = live.Pixels[1:]
	if targets.Match(truncated) != nil {
		t.Fatal("partial pixel batch")
	}
	live.PhysicalRegions[0], live.PhysicalRegions[3] = live.PhysicalRegions[3], live.PhysicalRegions[0]
	if targets.Match(live) != nil {
		t.Fatal("accepted reordered regions")
	}
	live.PhysicalRegions[0], live.PhysicalRegions[3] = live.PhysicalRegions[3], live.PhysicalRegions[0]
	live.FrameHeight++
	if targets.Match(live) != nil {
		t.Fatal("viewport changed")
	}
}

func TestTargetPlanBounds(t *testing.T) {
	ref := image.NewGray(image.Rect(0, 0, 1920, 1080))
	valid := osdxml.Tag{Box: []int{100, 95, 106, 101}}
	for _, tags := range [][]osdxml.Tag{nil, {{}}, {{Box: []int{0, 0, 0, 10}}}, {{Box: []int{-1, 0, 20, 20}}}, {valid, valid, valid, valid}} {
		if PlanTargets(tags, ref) != nil {
			t.Fatal("invalid plan", tags)
		}
	}
	targets := PlanTargets([]osdxml.Tag{valid}, ref)
	req := targets.Request()
	for i, r := range req.Regions {
		if slices.Contains(req.Regions[:i], r) {
			t.Fatal("duplicate sample", req.Regions)
		}
	}
	req.Regions[0].X++
	if req.Regions[0] == targets.Request().Regions[0] {
		t.Fatal("request changed reference geometry")
	}
}

func TestShortFieldValue(t *testing.T) {
	// A single small value inside a long, one-line field. The surrounding
	// background cannot serve as the second confirming patch.
	ref := image.NewGray(image.Rect(0, 0, 1920, 1080))
	tag := osdxml.Tag{Box: []int{100, 200, 300, 218}}
	r := tag.Rect(ref.Bounds().Size())
	for _, x := range []int{r.Min.X + 9, r.Min.X + 73, (r.Min.X + r.Max.X) / 2, r.Max.X - 11} {
		draw.Draw(ref, r, image.Black, image.Point{}, draw.Src)
		draw.Draw(ref, image.Rect(x, r.Min.Y+4, x+3, r.Max.Y-4), image.White, image.Point{}, draw.Src)
		targets := PlanTargets([]osdxml.Tag{tag}, ref)
		if !targets.Match(targetPixels(t, targets.Request(), ref, image.Point{}))[0] {
			t.Errorf("missed value at %d", x)
		}
		if targets.Match(targetPixels(t, targets.Request(), ref, image.Pt(20, 0)))[0] {
			t.Error("stale digit")
		}
	}
}

func TestTargetPlanRespectsNativeBatchBudget(t *testing.T) {
	tag := osdxml.Tag{Box: []int{100, 400, 160, 480}}
	// Nine full-sized native patches at 8K exceed the WGC pixel budget.
	// Planning must stop before a request can reach the capture worker.
	ref := image.NewGray(image.Rect(0, 0, 7680, 4320))
	if PlanTargets([]osdxml.Tag{tag, tag, tag}, ref) != nil {
		t.Fatal("oversized WGC batch")
	}
}
