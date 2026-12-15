package pixels

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"math/rand"
	"testing"
)

func TestSRGBBuckets(t *testing.T) {
	for i := 0; i <= 65536; i++ {
		x := float64(i) / 65536
		for _, v := range []float64{x, math.Nextafter(x, 0), math.Nextafter(x, 1), x + 0.5/65536} {
			if linearToSRGB8(v) != exactSRGB8(v) {
				t.Fatalf("mismatch at %v", v)
			}
		}
	}
}
func TestParallelToneRows(t *testing.T) {
	const w, h = 1921, 1081
	pitch := w*8 + 16
	src := make([]byte, pitch*h)
	rand.New(rand.NewSource(3)).Read(src)
	dst, err := RGBA16FToToneMappedNRGBA(src, w, h, pitch, 800)
	if err != nil {
		t.Fatal(err)
	}
	want := image.NewNRGBA(dst.Rect)
	toneRows(want, src, pitch, 100, 0, h)
	if !bytes.Equal(want.Pix, dst.Pix) {
		t.Fatal("row mismatch")
	}
}

func TestScreenshotPNG(t *testing.T) {
	for _, opaque := range []bool{true, false} {
		base := image.NewNRGBA(image.Rect(0, 0, 517, 201))
		rand.New(rand.NewSource(6)).Read(base.Pix)
		if opaque {
			for i := 3; i < len(base.Pix); i += 4 {
				base.Pix[i] = 255
			}
		}
		src := base.SubImage(image.Rect(2, 3, 514, 200)).(*image.NRGBA)
		data, err := EncodePNG(src)
		if err != nil {
			t.Fatal(err)
		}
		got, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if got.Bounds().Size() != src.Bounds().Size() {
			t.Fatal("size")
		}
		for y := 0; y < 197; y++ {
			for x := 0; x < 512; x++ {
				a, b, c, d := got.At(x, y).RGBA()
				e, f, g, h := src.At(x+2, y+3).RGBA()
				if a != e || b != f || c != g || d != h {
					t.Fatalf("pixel %d,%d", x, y)
				}
			}
		}
	}
}
