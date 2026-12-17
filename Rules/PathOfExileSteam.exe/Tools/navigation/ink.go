package main

import (
	"image"
	"image/color"
	"math"
)

// Glyph is centered on the marker. Output is premultiplied RGBA.
const patch = 104

func (d Decision) Show() bool {
	return d.Mode == "EXPLORE" || d.Mode == "RETURN" || d.Mode == "LANDMARK"
}
func (d Decision) Paintable() bool {
	return d.Show() && (d.Shape == solid || d.Shape == hollow) && d.Aim.Norm() >= 10
}

func glyph(d Decision, size int) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, size, size))
	if !d.Paintable() {
		return im
	}
	axis := d.Aim.Unit()
	tip := min(46., max(41., d.Aim.Norm()+6))
	tail := max(10., tip-32)
	hw := (tip - tail) * .48
	u := color.RGBA{20, 255, 232, 255}
	v := color.RGBA{0, 176, 180, 255}
	if d.Mode == "RETURN" {
		u, v = color.RGBA{255, 218, 84, 255}, color.RGBA{255, 142, 35, 255}
	}
	if d.Mode == "LANDMARK" {
		u, v = color.RGBA{190, 255, 116, 255}, color.RGBA{69, 220, 64, 255}
	}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b, a int
			for j := 0; j < 3; j++ {
				for i := 0; i < 3; i++ {
					dx := (float64(x)+(float64(i)+.5)/3)*patch/float64(size) - patch*.5
					dy := (float64(y)+(float64(j)+.5)/3)*patch/float64(size) - patch*.5
					f, h := dx*axis.X+dy*axis.Y, dx*axis.Y-dy*axis.X
					w := math.Abs(h)
					edge := min((tip-f)*.48-w, (f-tail)+.60*(w-hw))
					var c color.RGBA
					switch {
					case d.Shape == hollow && edge >= 3.45:
						continue
					case d.Shape == hollow && edge >= 2.45:
						c = color.RGBA{2, 14, 21, 241}
					case d.Shape == hollow && edge >= 0:
						c = u
						if edge < .52 {
							c = color.RGBA{238, 255, 252, 255}
						}
					case edge >= 0:
						c = u
						if h < 0 {
							c = v
						}
						if edge < .85 || w < .4 {
							c = color.RGBA{242, 255, 253, 255}
						}
					case edge >= -1.7:
						c = color.RGBA{4, 16, 26, 251}
					case edge >= -2.35:
						c = color.RGBA{4, 9, 14, 105}
					default:
						continue
					}
					r += int(c.R)
					g += int(c.G)
					b += int(c.B)
					a += int(c.A)
				}
			}
			im.SetRGBA(x, y, color.RGBA{byte(r / 9), byte(g / 9), byte(b / 9), byte(a / 9)})
		}
	}
	return im
}
