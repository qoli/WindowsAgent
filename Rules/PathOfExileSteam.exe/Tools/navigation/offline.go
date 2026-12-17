//go:build !windows

package main

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func load(name string) *crop {
	r, err := os.Open(name)
	if err != nil {
		panic(err)
	}
	defer r.Close()
	im, err := png.Decode(r)
	if err != nil {
		panic(err)
	}
	if im.Bounds().Dx() != width || im.Bounds().Dy() != height {
		panic("bad crop size")
	}
	p := new(crop)
	for k := range p {
		r, g, b, _ := im.At(k%width, k/width).RGBA()
		p[k] = rgb{byte(r >> 8), byte(g >> 8), byte(b >> 8)}
	}
	return p
}
func main() {
	var nav Navigator
	prev := -1
	enc := json.NewEncoder(os.Stdout)
	for _, name := range os.Args[1:] {
		t, err := strconv.Atoi(strings.TrimLeft(strings.TrimSuffix(filepath.Base(name), ".png"), "f"))
		if err != nil {
			panic(err)
		}
		if prev >= 0 && t != prev+1 {
			nav.reset()
		}
		prev = t
		img := inspect(load(name))
		d := nav.step(t, img)
		if out := os.Getenv("RENDER"); out != "" {
			base := image.NewRGBA(image.Rect(0, 0, width, height))
			for k, p := range img.pixels {
				base.SetRGBA(k%width, k/width, color.RGBA{p.r, p.g, p.b, 255})
			}
			draw.Draw(base, image.Rect(cx-patch/2, cy-patch/2, cx+patch/2, cy+patch/2), glyph(d, patch), image.Point{}, draw.Over)
			f, err := os.Create(filepath.Join(out, fmt.Sprintf("%05d.png", t)))
			if err != nil {
				panic(err)
			}
			if err = png.Encode(f, base); err != nil {
				panic(err)
			}
			if err = f.Close(); err != nil {
				panic(err)
			}
		}
		err = enc.Encode(d)
		if err != nil {
			panic(fmt.Sprint(err))
		}
	}
}
