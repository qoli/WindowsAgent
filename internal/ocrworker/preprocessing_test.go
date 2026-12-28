package ocrworker

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/imagefx"
	"github.com/qoli/WindowsAgent/internal/ocrregionsaction"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
)

func TestFXMethodsAndEvidence(t *testing.T) {
	for _, name := range []string{"recognize", "detectRecognize"} {
		params := map[string]any{}
		method, hash, err := prepareFX(params, name, nil)
		if err != nil || method != name || hash != "" || len(params) != 0 {
			t.Fatal("changed original request")
		}
	}
	var missing *Preprocessing
	if err := missing.check(nil, "", 1); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs("../../docs/examples/ocr-fx")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := ocrregionsaction.LoadForRule(filepath.Join(root, "Actions", "labels"), root)
	if err != nil {
		t.Fatal(err)
	}
	plan := cfg.FX
	params := map[string]any{}
	name, key, err := prepareFX(params, "detectRecognize", plan)
	if err != nil || name != "detectRecognizeFx" || key != ruleinventory.Hash(params["preprocessing"].(json.RawMessage)) {
		t.Fatal(name, key, err)
	}
	makePass := func(p imagefx.Program) PassEvidence {
		return PassEvidence{Filter: p.Filter, Backend: p.Backend, SourceSHA256: p.SourceSHA256, OutputSHA256: ruleinventory.Hash([]byte("image")), Images: 1}
	}
	sample := func() *Preprocessing {
		return &Preprocessing{PlanSHA256: key, Detection: []PassEvidence{makePass(plan.Detection[0])}, Recognition: []PassEvidence{makePass(plan.Recognition[0])}}
	}
	if err := sample().check(plan, key, 1); err != nil {
		t.Fatal(err)
	}
	if missing.check(plan, key, 1) == nil || sample().check(nil, "", 1) == nil {
		t.Fatal("unexpected or missing processing accepted")
	}
	for i, change := range []func(*Preprocessing){
		func(p *Preprocessing) { p.PlanSHA256 = "stale" },
		func(p *Preprocessing) { p.Detection = nil },
		func(p *Preprocessing) { p.Detection = append(p.Detection, p.Detection[0]) },
		func(p *Preprocessing) { p.Detection[0].Backend = "cpu" },
		func(p *Preprocessing) { p.Recognition[0].Filter = "other.fx" },
		func(p *Preprocessing) { p.Recognition[0].SourceSHA256 = ruleinventory.Hash(nil) },
		func(p *Preprocessing) { p.Recognition[0].OutputSHA256 = "malformed" },
		func(p *Preprocessing) { p.Recognition[0].Images = 2 },
		func(p *Preprocessing) { p.Recognition[0].ElapsedMS = math.NaN() },
	} {
		bad := sample()
		change(bad)
		if err := bad.check(plan, key, 1); err == nil {
			t.Errorf("accepted mismatch %d", i)
		}
	}
	empty := sample()
	empty.Recognition[0].Images = 0
	if empty.check(plan, key, 0) == nil {
		t.Fatal("nonempty digest for absent lines")
	}
	empty.Recognition[0].OutputSHA256 = ruleinventory.Hash(nil)
	if err := empty.check(plan, key, 0); err != nil {
		t.Fatal(err)
	}
	// Parameter substitution and the ordered recipe participate in identity.
	revised, err := imagefx.Load(root, []byte(strings.Replace(string(cfg.Preprocessing), "108", "109", 1)), true)
	if err != nil {
		t.Fatal(err)
	}
	_, key2, err := prepareFX(params, "detectRecognize", revised)
	if err != nil || key == key2 || sample().check(revised, key2, 1) == nil {
		t.Fatal("changed parameters reused prior evidence")
	}
}

func TestFXPassEvidenceRequiresExplicitMeasurements(t *testing.T) {
	for _, data := range []string{
		`{"images":0}`, `{"elapsedMs":0}`, `{"images":null,"elapsedMs":0}`, `{"images":0,"elapsedMs":null}`,
		`{"images":0,"elapsedMs":-1}`, `{"images":0,"elapsedMs":0,"extra":1}`, `{"images":1,"images":0,"elapsedMs":0}`,
	} {
		var p PassEvidence
		if err := json.Unmarshal([]byte(data), &p); err == nil {
			t.Errorf("accepted %s", data)
		}
	}
}

// Check an odd-sized image against an independent RGB reference. On Windows
// this compares both backends and a transition between backends in one pass list.
func TestFXPreviewKernels(t *testing.T) {
	worker := os.Getenv("PPOCR_FX_WORKER")
	if worker == "" {
		t.Skip("PPOCR_FX_WORKER is unset")
	}
	root := t.TempDir()
	filters := filepath.Join(root, "Filters")
	if err := os.Mkdir(filters, 0700); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"edge.fx": `int3 filter(int3 c) {
            return int3((c.r - 127) / 3 + 128, green(2,-2), blue(-2,2));
        }`,
		"shift.fx": `int3 filter(int3 c) {
            return int3(c.g + 12, c.b - 12, c.r);
        }`,
	} {
		if err := os.WriteFile(filepath.Join(filters, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const w, h = 257, 9
	src := make([]byte, w*h*3)
	for i := range src {
		src[i] = byte((i*31 + i/23) % 256)
	}
	want := make([]byte, len(src))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 3
			up := (max(y-2, 0)*w + min(x+2, w-1)) * 3
			down := (min(y+2, h-1)*w + max(x-2, 0)) * 3
			want[i] = byte(min(255, int(src[up+1])+12))
			want[i+1] = byte(max(0, int(src[down+2])-12))
			want[i+2] = byte((int(src[i])-127)/3 + 128)
		}
	}
	variants := [][2]string{{"cpu", "cpu"}}
	if runtime.GOOS == "windows" {
		variants = append(variants, [2]string{"d3d11", "d3d11"}, [2]string{"cpu", "d3d11"})
	}
	for _, pair := range variants {
		t.Run(strings.Join(pair[:], "-"), func(t *testing.T) {
			raw, err := json.Marshal(imagefx.Config{Detection: []imagefx.Pass{{Filter: "edge.fx", Backend: pair[0]}, {Filter: "shift.fx", Backend: pair[1]}}})
			if err != nil {
				t.Fatal(err)
			}
			plan, err := imagefx.Load(root, raw, true)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			rgb, ev, err := PreviewFX(ctx, worker, plan, w, h, src)
			if err != nil {
				t.Fatal(err)
			}
			if len(ev.Detection) != 2 || !bytes.Equal(rgb, want) {
				t.Error("unexpected FX pixels", ev)
			}
		})
	}
}
