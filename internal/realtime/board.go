package realtime

import (
	"image"
	"strings"
)

// BoardSpec binds one regular grid to a native display size. Pixel bounds
// are exclusive at bottom/right and do not grant any input.
type BoardSpec struct {
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Region   Rect   `json:"region"`
	Rows     int    `json:"rows"`
	Columns  int    `json:"columns"`
	Question string `json:"question"`
}

func (b BoardSpec) valid() bool {
	r := b.Region
	return b.Width > 0 && b.Height > 0 && r.valid() && r.Right <= b.Width && r.Bottom <= b.Height && b.Rows > 0 && b.Columns > 0 && b.Rows <= 144/b.Columns && r.divisibleBy(b.Columns, b.Rows) && strings.TrimSpace(b.Question) != ""
}

func (r Rect) divisibleBy(cols, rows int) bool {
	return (r.Right-r.Left)%cols == 0 && (r.Bottom-r.Top)%rows == 0
}

func (b BoardSpec) grid(w, h int) (*gridView, error) {
	if !b.valid() || b.Width != w || b.Height != h {
		return nil, ErrDisplay
	}
	r := b.Region
	return &gridView{Region: image.Rect(r.Left, r.Top, r.Right, r.Bottom), Rows: b.Rows, Columns: b.Columns, Question: b.Question}, nil
}
