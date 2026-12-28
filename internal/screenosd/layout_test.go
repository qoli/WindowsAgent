package screenosd

import (
	"image"
	"slices"
	"testing"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/osdxml"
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

func TestReferenceCaption(t *testing.T) {
	l := Layer{Layout: osdxml.Layout{Tags: []osdxml.Tag{{Label: "搜尋框"}, {Arrow: true, Label: " 數值 "}, {Label: "選項"}}}}
	for _, tc := range []struct {
		list  bool
		marks []bool
		want  string
	}{
		{true, nil, ""},
		{true, []bool{true, true, true}, ""},
		{true, []bool{true, false, true}, "原圖標籤　2. 數值"},
		{true, []bool{false, false, false}, "原圖標籤　1. 搜尋框　2. 數值　3. 選項"},
		{false, []bool{false, false, false}, ""},
		{true, []bool{false}, ""},
	} {
		l.ListUnverified, l.Marks = tc.list, tc.marks
		if got := l.referenceCaption(); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.marks, got, tc.want)
		}
	}
}
