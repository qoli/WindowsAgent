package main

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestExampleStage(t *testing.T) {
	root, err := filepath.Abs("../../../docs/examples/ocr-fx")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct{ id, stage, backend string }{
		{"demo/labels", "detection", "d3d11"}, {"demo/labels", "recognition", "cpu"}, {"demo/line", "recognition", "cpu"},
		{"demo/line", "detection", ""}, {"demo/line", "other", ""}, {"demo/unknown", "recognition", ""},
	} {
		plan, err := loadStage(root, x.id, x.stage)
		if x.backend == "" {
			if err == nil {
				t.Fatalf("accepted %s %s", x.id, x.stage)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		all := append(plan.Detection, plan.Recognition...)
		if len(all) != 1 || all[0].Backend != x.backend {
			t.Fatal(plan)
		}
	}
}

func TestRGB24PNG(t *testing.T) {
	p := filepath.Join(t.TempDir(), "test.png")
	data := []byte{255, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 0}
	if err := writePNG(p, 2, 2, data); err != nil {
		t.Fatal(err)
	}
	if err := writePNG(p, 2, 2, make([]byte, len(data))); err == nil {
		t.Fatal("overwrote existing PNG")
	}
	w, h, rgb, err := readPNG(p)
	if err != nil || w != 2 || h != 2 || !bytes.Equal(data, rgb) {
		t.Fatal(w, h, rgb, err)
	}
	for _, rect := range []image.Rectangle{image.Rect(0, 0, 500, 600), image.Rect(0, 0, 1, 1)} {
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewRGBA(rect)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := readPNG(p); err == nil {
			t.Fatal("accepted oversized or transparent PNG")
		}
	}
}

// Set PPOCR_FX_WORKER to a Release DLL or executable to exercise the real
// cross-language transport, pixel results and provenance without a model.
func TestWorkerPreview(t *testing.T) {
	worker := os.Getenv("PPOCR_FX_WORKER")
	if worker == "" {
		t.Skip("PPOCR_FX_WORKER is unset")
	}
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "in.png"), filepath.Join(dir, "out.png")
	if err := writePNG(src, 3, 1, []byte{20, 20, 20, 50, 50, 50, 100, 100, 100}); err != nil {
		t.Fatal(err)
	}
	if err := run("../../../docs/examples/ocr-fx", "demo/line", "recognition", worker, src, dst); err != nil {
		t.Fatal(err)
	}
	w, h, rgb, err := readPNG(dst)
	if err != nil || w != 3 || h != 1 || !bytes.Equal(rgb, []byte{0, 0, 0, 60, 60, 60, 160, 160, 160}) {
		t.Fatal(w, h, rgb, err)
	}
}
