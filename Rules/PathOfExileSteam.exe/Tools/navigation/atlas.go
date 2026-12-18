package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"sort"
	"time"

	"github.com/qoli/WindowsAgent/Rules/PathOfExileSteam.exe/Tools/navigation/feed"
)

// Atlas observes the same crop as V9. It never feeds guessed routes, public
// landmarks or event state back into the navigator.
type atlas struct {
	nav       Navigator
	last      time.Time
	slot      int
	segment   int
	epoch     int64
	tiles     map[feed.Point]*maskTile
	trail     [][]feed.Point
	symbols   []symbol
	waypoints []waypoint
}

type maskTile struct {
	im      *image.Paletted
	encoded []byte
	ink     image.Rectangle
}

var palette = color.Palette{color.Transparent, color.RGBA{248, 233, 204, 255}, color.RGBA{113, 193, 228, 255}}

func point(p Pt) feed.Point { return feed.Point{round(p.X), round(p.Y)} }

func (a *atlas) sample(at time.Time, pixels *crop) (feed.Frame, error) {
	// Count relative sample slots. Timestamps near the UTC second boundary
	// can straddle two calendar seconds even at a steady 1 Hz.
	if elapsed := at.Sub(a.last); !a.last.IsZero() && (elapsed < 500*time.Millisecond || elapsed > 1500*time.Millisecond) {
		a.nav.reset()
	}
	a.last = at
	a.slot++
	t := a.slot
	img := inspect(pixels)
	d := a.nav.step(t, img)
	if a.segment != d.Segment || a.epoch == 0 {
		a.epoch = at.UnixMilli()
		a.segment = d.Segment
		a.tiles = make(map[feed.Point]*maskTile)
		a.trail = nil
		a.symbols = nil
		a.waypoints = nil
	}
	out := feed.Frame{Version: feed.Version, At: at.UnixMilli(), Segment: a.epoch, Status: "live", Mode: d.Mode}
	if img.visible() {
		p := point(d.P)
		out.Player = &p
		if d.Paintable() {
			v := point(d.Aim)
			out.Aim = &v
			out.Shape = d.Shape
		}
		if !d.Linked || len(a.trail) == 0 {
			a.trail = append(a.trail, []feed.Point{p})
		} else {
			i := len(a.trail) - 1
			line := a.trail[i]
			if line[len(line)-1] != p {
				a.trail[i] = append(line, p)
			}
		}
		for _, door := range d.Doors {
			out.Doors = append(out.Doors, point(door.Pos))
		}
		// Bound long same-zone view sessions independently of the V9 plan.
		if len(a.trail) > 512 {
			a.trail = a.trail[len(a.trail)-512:]
		}
		if line := a.trail[len(a.trail)-1]; len(line) > 4096 {
			a.trail[len(a.trail)-1] = line[len(line)-4096:]
		}
		a.markWaypoint(img, d.P, t)
		a.markSymbols(img, d.P, t)
		a.observe(img, p)
	} else {
		out.Status = "hidden"
	}
	for _, w := range a.waypoints {
		if w.seen >= waypointFrames {
			out.Waypoints = append(out.Waypoints, point(w.pos))
		}
	}
	for _, s := range a.symbols {
		if s.seen < 2 {
			continue
		}
		if s.blue && !a.nearWaypoint(s.pos) {
			out.Beacons = append(out.Beacons, point(s.pos))
		} else if !s.blue {
			out.Transitions = append(out.Transitions, point(s.pos))
		}
	}
	out.Trail = a.trail
	var extent image.Rectangle
	for origin, tile := range a.tiles {
		if tile.encoded == nil {
			tile.ink = image.Rectangle{}
			for i, v := range tile.im.Pix {
				if v != 0 {
					x, y := i%feed.TileSize+origin[0], i/feed.TileSize+origin[1]
					tile.ink = tile.ink.Union(image.Rect(x, y, x+1, y+1))
				}
			}
			if tile.ink.Empty() {
				delete(a.tiles, origin)
				continue
			}
			var b bytes.Buffer
			if err := png.Encode(&b, tile.im); err != nil {
				return out, err
			}
			tile.encoded = b.Bytes()
		}
		extent = extent.Union(tile.ink)
		out.Tiles = append(out.Tiles, feed.Tile{Origin: origin, Mask: tile.encoded})
	}
	if !extent.Empty() {
		out.Bounds = []feed.Point{{extent.Min.X, extent.Min.Y}, {extent.Max.X, extent.Max.Y}}
	}
	sort.Slice(out.Tiles, func(i, j int) bool {
		p, q := out.Tiles[i].Origin, out.Tiles[j].Origin
		if p[1] == q[1] {
			return p[0] < q[0]
		}
		return p[1] < q[1]
	})
	return out, nil
}

// Retain individual line pixels rather than the 4px routing lattice. A
// revisited crop replaces old frontiers. The player glyph occludes its centre.
func (a *atlas) observe(f *Image, p feed.Point) {
	const size = feed.TileSize
	for y := 9; y < height-9; y++ {
		for x := 9; x < width-9; x++ {
			dx, dy := x-cx, y-cy
			if dx*dx+dy*dy < 100 {
				continue
			}
			i := y*width + x
			v := mapLine(f.pixels[i], lineContrast(f, i))
			wx, wy := p[0]+dx, p[1]+dy
			origin := feed.Point{wx &^ (size - 1), wy &^ (size - 1)}
			tile := a.tiles[origin]
			if tile == nil {
				if v == 0 {
					continue
				}
				tile = &maskTile{im: image.NewPaletted(image.Rect(0, 0, size, size), palette)}
				a.tiles[origin] = tile
			}
			loc := (wy-origin[1])*size + wx - origin[0]
			if tile.im.Pix[loc] != v {
				tile.im.Pix[loc] = v
				tile.encoded = nil
			}
		}
	}
}

type symbol struct {
	pos        Pt
	last, seen int
	blue       bool
}

// Transition and blue map glyph candidates must recur in map space. Neither
// glyph alone tells us its destination or even whether it is interactable.
func (a *atlas) markSymbols(f *Image, p Pt, t int) {
	var mask [width * height]byte
	for i, c := range f.pixels {
		r, g, b := int(c.r), int(c.g), int(c.b)
		switch {
		case r >= 223 && g >= 85 && g <= 187 && b < 85 && r-g >= 65:
			mask[i] = 1
		case b >= 224 && g >= 125 && g-r > 30 && b-g > 22:
			mask[i] = 2
		}
	}
	for i, k := range mask {
		if k == 0 {
			continue
		}
		mask[i] = 0
		q := []int{i}
		x0, y0, x1, y1 := i%width, i/width, i%width, i/width
		for j := 0; j < len(q); j++ {
			u := q[j]
			x, y := u%width, u/width
			x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
			for _, v := range [...]int{u - width, u + width, u - 1, u + 1} {
				if v >= 0 && v < len(mask) && abs(v%width-x) <= 1 && mask[v] == k {
					mask[v] = 0
					q = append(q, v)
				}
			}
		}
		w, h := x1-x0+1, y1-y0+1
		if x0 < 5 || y0 < 5 || x1 >= width-5 || y1 >= height-5 || w > 24 || h > 24 || len(q) < 16 {
			continue
		}
		if k == 1 && (w < 6 || h < 8 || len(q) < 44 || w > h+2) || k == 2 && (w < 4 || h < 4) {
			continue
		}
		offset := Pt{float64(x0+x1)/2 - cx, float64(y0+y1)/2 - cy}
		if offset.Norm() < 12 {
			continue
		}
		pos := p.Add(offset)
		found := false
		for j := range a.symbols {
			s := &a.symbols[j]
			if s.blue != (k == 2) || s.pos.Sub(pos).Norm() > 10 {
				continue
			}
			if s.last != t {
				s.seen++
				s.last = t
				s.pos = s.pos.Add(pos.Sub(s.pos).Scale(1 / float64(s.seen)))
			}
			found = true
			break
		}
		if !found && len(a.symbols) < 96 {
			a.symbols = append(a.symbols, symbol{pos, t, 1, k == 2})
		}
	}
}
