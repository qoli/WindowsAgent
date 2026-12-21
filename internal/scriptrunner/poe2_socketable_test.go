package scriptrunner

import (
	"image/png"
	"os"
	"testing"
)

func TestSocketableSplitView(t *testing.T) {
	file := os.Getenv("POE2_TEST_SPLIT_PNG")
	var pixel = func(x, y int) int { return 0 }
	if file != "" {
		f, e := os.Open(file)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		pic, e := png.Decode(f)
		if e != nil {
			t.Fatal(e)
		}
		pixel = func(x, y int) int { r, g, b, _ := pic.At(x, y).RGBA(); return int(r>>8)<<16 | int(g>>8)<<8 | int(b>>8) }
	}
	for _, blank := range []int{0, 392, 628, 636} {
		f := &snapshotFrame{pixel: func(x, y int) int {
			if blank != 0 && x >= blank && x < blank+28 {
				return 0
			}
			return pixel(x, y)
		}}
		r, e := readSnapshotFrame(t, "socketable-split-view", f, map[string]any{})
		want := "UNKNOWN"
		if file != "" && blank == 0 {
			want = "NINE_ONE"
		}
		if e != nil || r["state"] != want {
			t.Fatal(blank, r, e)
		}
	}
}
