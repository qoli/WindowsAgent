// Package osdxml is a display-only interchange format. A document describes
// one complete scene, independent of which application or chat produced it.
package osdxml

import (
	"bytes"
	"encoding/xml"
	"errors"
	"image"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxBytes = 4096

type Tag struct {
	Arrow bool
	Label string
	Box   []int
}
type Layout struct {
	Summary  string
	Position []int
	Tags     []Tag
}

func (t Tag) Points(size image.Point) (image.Point, image.Point) {
	point := func(a, b int) image.Point {
		return image.Pt(min(size.X-1, a*size.X/1000), min(size.Y-1, b*size.Y/1000))
	}
	return point(t.Box[0], t.Box[1]), point(t.Box[2], t.Box[3])
}

// Rect is the visual verification target. For an arrow only its tip
// identifies the item. Movement under the shaft is unrelated.
func (t Tag) Rect(size image.Point) image.Rectangle {
	if t.Arrow {
		_, tip := t.Points(size)
		w, h := min(size.X, max(1, 44*size.X/1920)), min(size.Y, max(1, 30*size.Y/1080))
		x, y := min(size.X-w, max(0, tip.X-w/2)), min(size.Y-h, max(0, tip.Y-h/2))
		return image.Rect(x, y, x+w, y+h)
	}

	return image.Rect(t.Box[0]*size.X/1000, t.Box[1]*size.Y/1000, t.Box[2]*size.X/1000, t.Box[3]*size.Y/1000)
}

func (t Tag) Bounds(size image.Point) image.Rectangle {
	if !t.Arrow {
		return t.Rect(size)
	}
	from, to := t.Points(size)
	return image.Rect(min(from.X, to.X), min(from.Y, to.Y), max(from.X, to.X)+1, max(from.Y, to.Y)+1).Inset(-max(1, size.Y/90)).Union(t.Rect(size))
}

func text(s string, limit int) bool {
	return strings.TrimSpace(s) != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit && strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
	}) < 0
}

func coordinates(v []int, n int) bool {
	if len(v) != n {
		return false
	}
	for _, i := range v {
		if i < 0 || i > 1000 {
			return false
		}
	}
	return true
}

func (l Layout) Valid() bool {
	if (l.Summary == "" && len(l.Tags) == 0) || (l.Summary != "" && !text(l.Summary, 180)) || !coordinates(l.Position, 2) || len(l.Tags) > 3 {
		return false
	}
	for _, t := range l.Tags {
		if !text(t.Label, 16) || !coordinates(t.Box, 4) {
			return false
		}
		w, h := t.Box[2]-t.Box[0], t.Box[3]-t.Box[1]
		if t.Arrow {
			if w*w+h*h < 400 {
				return false
			}
		} else if w < 6 || h < 6 || w*h > 300000 {
			return false
		}
	}
	return true
}

var errLayout = errors.New("invalid display XML")

func numbers(attrs []xml.Attr, names ...string) ([]int, error) {
	if len(attrs) != len(names) {
		return nil, errLayout
	}
	v := make([]int, len(names))
	for i, name := range names {
		found := false
		for _, a := range attrs {
			if a.Name == (xml.Name{Local: name}) {
				n, err := strconv.ParseUint(a.Value, 10, 16)
				if found || err != nil || len(a.Value) > 4 || n > 1000 {
					return nil, errLayout
				}
				found = true
				v[i] = int(n)
			}
		}
		if !found {
			return nil, errLayout
		}
	}
	return v, nil
}

// Parse accepts only overlay/text/tag/arrow, no scripting, links, stylesheets,
// namespaces, external entities, nested markup or additional documents.
func Parse(data []byte) (Layout, error) {
	if len(data) > MaxBytes || !utf8.Valid(data) || bytes.Contains(data, []byte("<!")) || bytes.Contains(data, []byte("<?")) {
		return Layout{}, errLayout
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	var l Layout
	var stack []string
	var value strings.Builder
	for {
		token, err := d.Token()
		if err == io.EOF && len(stack) == 0 && l.Valid() {
			return l, nil
		}
		if err != nil {
			return Layout{}, errLayout
		}
		switch x := token.(type) {
		case xml.StartElement:
			if x.Name.Space != "" {
				return Layout{}, errLayout
			}
			name := x.Name.Local
			switch {
			case len(stack) == 0 && name == "overlay" && l.Position == nil:
				if len(x.Attr) == 0 {
					l.Position = []int{12, 82}
				} else {
					l.Position, err = numbers(x.Attr, "x", "y")
				}
			case len(stack) == 1 && name == "text" && len(x.Attr) == 0 && l.Summary == "" && len(l.Tags) == 0:
				value.Reset()
			case len(stack) == 1 && (name == "tag" || name == "arrow") && len(l.Tags) < 3:
				var box []int
				box, err = numbers(x.Attr, "x1", "y1", "x2", "y2")
				l.Tags = append(l.Tags, Tag{Box: box, Arrow: name == "arrow"})
				value.Reset()
			default:
				return Layout{}, errLayout
			}
			if err != nil {
				return Layout{}, err
			}
			stack = append(stack, name)
		case xml.CharData:
			if len(stack) == 2 {
				value.Write(x)
			} else if len(bytes.TrimSpace(x)) != 0 {
				return Layout{}, errLayout
			}
		case xml.EndElement:
			if len(stack) == 0 || stack[len(stack)-1] != x.Name.Local {
				return Layout{}, errLayout
			}
			switch x.Name.Local {
			case "text":
				if !text(value.String(), 180) {
					return Layout{}, errLayout
				}
				l.Summary = value.String()
			case "tag", "arrow":
				l.Tags[len(l.Tags)-1].Label = value.String()
			}
			stack = stack[:len(stack)-1]
		default:
			return Layout{}, errLayout
		}
	}
}
