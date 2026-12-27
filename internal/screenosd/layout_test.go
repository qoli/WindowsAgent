package screenosd

import (
	"image"
	"image/color"
	"slices"
	"testing"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/osdxml"
	"github.com/qoli/WindowsAgent/internal/regionbatch"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestPlaceCardAndTag(t *testing.T) {
	a := osdxml.Layout{Position: []int{12, 82}, Tags: []osdxml.Tag{{Label: "抗性加成", Box: []int{30, 120, 225, 168}}}}
	screen := image.Pt(2560, 1440)
	size := image.Pt(600, 220)
	r := cardBounds(a, screen, size, 16)
	if r.Overlaps(a.Tags[0].Rect(screen)) || r.Size() != size {
		t.Fatal("covered target", r)
	}
	a.Position = []int{443, 146}
	r = cardBounds(a, screen, size, 16)
	if r.Min != image.Pt(1134, 210) {
		t.Fatal("ignored free model location", r)
	}
	a.Position = []int{1000, 1000}
	r = cardBounds(a, screen, size, 16)
	if r.Max != image.Pt(2544, 1424) {
		t.Fatal("not clamped", r)
	}
	tab := place(screen, image.Pt(158, 36), []image.Point{{2500, 1400}, {2000, 1050}}, []image.Rectangle{r}, 5)
	if tab.Overlaps(r) || tab.Min.X != 2000 {
		t.Fatal("covered card", tab)
	}
}
func TestWrapCJKAndLongWords(t *testing.T) {
	for _, v := range []struct {
		text         string
		width, limit int
		expected     []string
	}{
		{"建議留下，正在用。", 4, 4, []string{"建議留", "下，正在", "用。"}},
		{"建議保留 +38% 抗性", 7, 3, []string{"建議保留", "+38% 抗性"}},
		{"abcdefghi", 4, 2, []string{"abcd", "efg…"}},
		{"這裡✅", 3, 1, []string{"這裡✅"}},
	} {
		got := wrap(v.text, v.width, v.limit, utf8.RuneCountInString)
		if !slices.Equal(got, v.expected) {
			t.Errorf("%v -> %q, expected %q", v.text, got, v.expected)
		}
	}
}
func TestVerifyMarksIndependently(t *testing.T) {
	screen := image.Pt(1920, 1080)
	tags := []osdxml.Tag{{Box: []int{10, 10, 120, 63}}, {Box: []int{700, 300, 790, 510}}, {Box: []int{930, 910, 1000, 1000}}}
	req, ok := TagRequest(tags, screen)
	if !ok || len(req.Regions) != 9 {
		t.Fatal("mapping")
	}
	if _, ok := TagRequest(tags, image.Pt(1920, 1200)); ok {
		t.Fatal("ambiguous viewport")
	}
	plan, err := regionbatch.Map(req, screen.X, screen.Y)
	check(t, err)
	original := image.NewRGBA(image.Rectangle{Max: screen})
	live := capture.RegionResult{FrameWidth: screen.X, FrameHeight: screen.Y, PhysicalRegions: plan.Regions, Viewport: plan.Viewport}
	for i, r := range plan.Regions {
		for y := r.Top; y < r.Top+r.Height; y++ {
			for x := r.Left; x < r.Left+r.Width; x++ {
				v := uint8(32)
				if x%2 == 0 && i < 6 {
					v = 180
				}
				original.SetRGBA(x, y, color.RGBA{R: v, G: 128, B: 50, A: 255})
				pixel := uint32(v)<<16 | 0x8032
				if i == 1 || i == 3 || i == 5 {
					pixel = 0xffffff
				}
				live.Pixels = append(live.Pixels, pixel)
			}
		}
	}
	if result := MatchTags(original, req, live); !slices.Equal(result, []bool{true, false, false}) {
		t.Fatal("expected one stable, one changed, one empty", result)
	}
	live.Pixels = live.Pixels[1:]
	if MatchTags(original, req, live) != nil {
		t.Fatal("partial pixel batch")
	}
	live.FrameHeight++
	if MatchTags(original, req, live) != nil {
		t.Fatal("viewport changed")
	}
}
