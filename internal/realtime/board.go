package realtime

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"image"
	"strings"
)

// BoardSpec binds one regular grid to a native display size. Pixel bounds
// are exclusive at bottom/right and do not grant any input.
type BoardSpec struct {
	Layout   *Layout `json:"layout,omitempty"`
	Labels   string  `json:"labels"`
	Center   int     `json:"center,omitempty"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	Region   Rect    `json:"region"`
	Rows     int     `json:"rows"`
	Columns  int     `json:"columns"`
	Question string  `json:"question"`
}

func (b BoardSpec) valid() bool {
	r := b.Region
	if len(b.Labels) < 2 {
		return false
	}
	for i, c := range b.Labels {
		if c < 'A' || c > 'Z' || strings.ContainsRune(b.Labels[:i], c) {
			return false
		}
	}
	return b.validLayout() && b.Width > 0 && b.Height > 0 && r.valid() && r.Right <= b.Width && r.Bottom <= b.Height && b.Rows > 0 && b.Columns > 0 && b.Rows <= 144/b.Columns && r.divisibleBy(b.Columns, b.Rows) && b.Center >= 0 && b.Center <= min((r.Right-r.Left)/b.Columns, (r.Bottom-r.Top)/b.Rows) && strings.TrimSpace(b.Question) != ""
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

type cellReading struct {
	Label     string `json:"label"`
	Sequence  uint64 `json:"sequence"`
	Branch    int    `json:"branch"`
	Signature string `json:"signature"`
}
type tileCache map[[32]byte]cellReading

func tileKey(p *evidencereader.Sample, r image.Rectangle, side int) [32]byte {
	if side > 0 {
		x, y := r.Min.X+(r.Dx()-side)/2, r.Min.Y+(r.Dy()-side)/2
		r = image.Rect(x, y, x+side, y+side)
	}
	h := sha256.New()
	for y := r.Max.Y - 1; y >= r.Min.Y; y-- {
		offset := 4 * ((p.Height-1-y)*p.Width + r.Min.X)
		h.Write(p.Pixels[offset : offset+4*r.Dx()])
	}
	return [32]byte(h.Sum(nil))
}

func (s *Session) scanBoard(t *Turn, ask questionFunc, boundary func(Stage) error) error {
	b, g, p := s.task.Board, t.Grid, t.Sample
	if len(p.Pixels) != 4*p.Width*p.Height {
		return ErrFrame
	}
	next := tileCache{}

	for row := 0; row < g.Rows; row++ {

		for col := 0; col < g.Columns; col++ {
			if err := boundary(Zoom); err != nil {
				return err
			}
			r := g.cell(row, col)
			key := tileKey(p, r, b.Center)
			entry, ok := next[key]
			if !ok {
				entry, ok = s.tiles[key]
			}
			if !ok {
				label, err := ask(Classify, b.Question+" Output only one letter from "+b.Labels+" or ? if unclear.", &r)
				if err != nil {
					return err
				}
				label = strings.TrimSpace(label)
				if len(label) != 1 || !strings.Contains(b.Labels, label) {
					return ErrOutput
				}
				entry = cellReading{label, p.Sequence, len(t.Branches) - 1, fmt.Sprintf("%x", key)}
			}
			next[key] = entry
			g.Cells = append(g.Cells, entry)

		}
	}
	if err := boundary(Zoom); err != nil {
		return err
	}
	state, err := b.assemble(reference(p.Header), g.Cells)
	if err != nil {
		return err
	}
	s.tiles = next
	t.Board = state
	data, _ := json.Marshal(struct {
		Rows   []string       `json:"rows"`
		Counts map[string]int `json:"counts"`
	}{state.Rows, state.Counts})
	t.Reading += "\nCurrent fixed grid. Rows top to bottom, letters left to right. " + b.Question + "\n" + string(data)
	return nil
}

// BoardState exists only after every current address has a valid reading.
// Previous labels are never consulted by address.
type BoardState struct {
	Choices []Choices      `json:"choices,omitempty"`
	Frame   FrameRef       `json:"frame"`
	Rows    []string       `json:"rows"`
	Counts  map[string]int `json:"counts"`
}

func (b BoardSpec) assemble(frame FrameRef, cells []cellReading) (*BoardState, error) {
	if len(cells) != b.Rows*b.Columns {
		return nil, ErrOutput
	}
	state := &BoardState{Frame: frame, Counts: make(map[string]int)}
	for row := 0; row < b.Rows; row++ {
		var line strings.Builder
		for _, cell := range cells[row*b.Columns : (row+1)*b.Columns] {
			if len(cell.Label) != 1 || !strings.Contains(b.Labels, cell.Label) || cell.Sequence > frame.Sequence || cell.Sequence == 0 || cell.Branch < 0 {
				return nil, ErrOutput
			}
			state.Counts[cell.Label]++
			line.WriteString(cell.Label)
		}
		state.Rows = append(state.Rows, line.String())
	}
	return state, nil
}
