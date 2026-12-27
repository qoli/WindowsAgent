//go:build windows && amd64

package screenosd

import (
	"image"
	"math"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

var fillPolygon = windows.NewLazySystemDLL("gdi32.dll").NewProc("Polygon")

// Draw a high contrast outline and a filled arrow in the same coordinate
// system as the scene. Stop just before the item to keep its glyph visible.
func (c *canvas) arrow(from, to image.Point, color uint32) {
	dx, dy := float64(to.X-from.X), float64(to.Y-from.Y)
	length := math.Hypot(dx, dy)
	if length < 1 {
		return
	}
	dx, dy = dx/length, dy/length
	vertex := func(along, across float64) win.POINT {
		return win.POINT{X: int32(from.X) + int32(math.Round(along*dx-across*dy)), Y: int32(from.Y) + int32(math.Round(along*dy+across*dx))}
	}
	span := length - min(float64(c.u(7)), length*.17)
	head := min(float64(c.u(20)), span*.55)
	width := min(float64(c.u(3)), head*.28)
	layer := func(pad float64, tint uint32) {
		edge := span - head - pad
		pts := [7]win.POINT{vertex(-pad, width+pad), vertex(edge, width+pad), vertex(edge, head*.52+pad*1.5), vertex(span+1.8*pad, 0), vertex(edge, -head*.52-pad*1.5), vertex(edge, -width-pad), vertex(-pad, -width-pad)}
		b, _, _ := solidBrush.Call(uintptr(colorRef(tint)))
		if b == 0 {
			c.failed = true
			return
		}
		old := win.SelectObject(c.dc, win.HGDIOBJ(b))
		ok, _, _ := fillPolygon.Call(uintptr(c.dc), uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
		win.SelectObject(c.dc, old)
		win.DeleteObject(win.HGDIOBJ(b))
		if ok == 0 {
			c.failed = true
		}
	}
	layer(float64(c.u(2)), ink)
	layer(0, color)
}

func arrowTabs(from, to image.Point, width, height, gap int) []image.Point {
	hor, vert := from.X+gap, from.Y+gap
	if to.X >= from.X {
		hor = from.X - gap - width
	}
	if to.Y >= from.Y {
		vert = from.Y - gap - height
	}
	side, above := image.Pt(hor, from.Y-height/2), image.Pt(from.X-width/2, vert)
	d := to.Sub(from)
	if d.Y*d.Y > d.X*d.X {
		side, above = above, side
	}
	return []image.Point{side, above, image.Pt(hor, vert), image.Pt(from.X-width/2, from.Y-height/2)}
}
