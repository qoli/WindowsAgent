// Command preview renders one Rule-owned preprocessing stage on a local PNG.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/qoli/WindowsAgent/internal/imagefx"
	"github.com/qoli/WindowsAgent/internal/ocraction"
	"github.com/qoli/WindowsAgent/internal/ocrregionsaction"
	"github.com/qoli/WindowsAgent/internal/ocrworker"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
)

func main() {
	root := flag.String("rule-dir", "", "directory with rule.json and Filters/")
	id := flag.String("action", "", "OCR Action ID")
	stage := flag.String("stage", "", "detection or recognition")
	worker := flag.String("worker", "", "trusted PpOcr.DirectML executable or DLL")
	src := flag.String("input", "", "opaque input PNG (a region or one text line)")
	dst := flag.String("output", "", "new PNG for the processed image")
	flag.Parse()
	if flag.NArg() != 0 || *root == "" || *id == "" || *stage == "" || *worker == "" || *src == "" || *dst == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*root, *id, *stage, *worker, *src, *dst); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(root, id, stage, worker, src, dst string) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	plan, err := loadStage(abs, id, stage)
	if err != nil {
		return err
	}
	w, h, rgb, err := readPNG(src)
	if err != nil {
		return err
	}
	path, err := filepath.Abs(worker)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	result, evidence, err := ocrworker.PreviewFX(ctx, path, plan, w, h, rgb)
	if err != nil {
		return err
	}
	if err := writePNG(dst, w, h, result); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(evidence)
}

func loadStage(root, id, stage string) (*imagefx.Plan, error) {
	data, err := ruleinventory.Read(root, rules.RuleFilename, 64<<10)
	if err != nil {
		return nil, err
	}
	d, err := rules.ParseDescriptor(data)
	if err != nil {
		return nil, err
	}
	action, ok := d.Actions[id]
	if !ok {
		return nil, fmt.Errorf("undeclared Action %q", id)
	}
	if _, err := ruleinventory.Read(root, action.Path+"/manifest.json", 32<<10); err != nil {
		return nil, err
	}
	path := filepath.Join(root, filepath.FromSlash(action.Path))
	var plan *imagefx.Plan
	switch action.Runtime {
	case rules.PpOcrActionRuntimeV1:
		c, err := ocraction.LoadForRule(path, root)
		if err != nil {
			return nil, err
		}
		plan = c.FX
	case rules.PpOcrTextRegionsActionRuntimeV1:
		c, err := ocrregionsaction.LoadForRule(path, root)
		if err != nil {
			return nil, err
		}
		plan = c.FX
	default:
		return nil, fmt.Errorf("Action %q is not a PP-OCR Action", id)
	}
	if plan != nil {
		if stage == "detection" && len(plan.Detection) > 0 {
			plan.Recognition = []imagefx.Program{}
			return plan, nil
		}
		if stage == "recognition" && len(plan.Recognition) > 0 {
			plan.Detection = []imagefx.Program{}
			return plan, nil
		}
	}
	return nil, fmt.Errorf("Action %q has no %q FX stage", id, stage)
}

func readPNG(path string) (int, int, []byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, nil, err
	}
	defer f.Close()
	const limit = 8 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return 0, 0, nil, err
	}
	if len(data) > limit {
		return 0, 0, nil, errors.New("PNG exceeds 8 MiB")
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, nil, err
	}
	w, h := config.Width, config.Height
	if w > 4096 || h > 2048 || w*h > ocrregionsaction.MaxRegionPixels {
		return 0, 0, nil, errors.New("PNG exceeds the OCR region limit")
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return 0, 0, nil, err
	}
	rgb := make([]byte, 0, w*h*3)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			if a != 65535 {
				return 0, 0, nil, errors.New("input must be opaque")
			}
			rgb = append(rgb, byte(r>>8), byte(g>>8), byte(b>>8))
		}
	}
	return w, h, rgb, nil
}

func writePNG(path string, w, h int, rgb []byte) error {
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		copy(img.Pix[i*4:i*4+3], rgb[i*3:i*3+3])
		img.Pix[i*4+3] = 255
	}
	if err := errors.Join(png.Encode(dst, img), dst.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}
