// Package locator defines the local, frame-bound pointer localization tools.
package locator

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/qoli/WindowsAgent/internal/strictjson"
)

const (
	GridSize = 8
	Text     = "locate-text"
	Object   = "locate-object"
	VLM      = "locate-vlm"
)

type Tools []string

func (t Tools) Effective() Tools {
	if t == nil {
		return Tools{Text, Object}
	}
	return slices.Clone(t)
}

func (t Tools) Validate() error {
	if t != nil && len(t) == 0 {
		return errors.New("empty locators")
	}
	for i, v := range t {
		if v != Text && v != Object && v != VLM || slices.Contains(t[:i], v) {
			return errors.New("invalid or duplicate locator")
		}
	}
	return nil
}

func (t Tools) VLMOnly() bool { return len(t) == 1 && t[0] == VLM }

func (t Tools) Policy() string {
	s := "\nEach pointer target (including both DRAG endpoints) is one JSON object. Choose one enabled tool per target. No coordinates."
	for _, tool := range t.Effective() {
		switch tool {
		case Text:
			s += "\nVisible label: " + `{"tool":"locate-text","text":"Settings","roi":[2,4]}` + fmt.Sprintf(" Use exact visible text. For text, roi is a coarse %[1]dx%[1]d grid [column,row]. The leftmost column is 1, the rightmost is %[1]d. The top row is 1, the bottom is %[1]d. Top left is [1,1].", GridSize)
		case Object:
			s += "\nVisual object: " + `{"tool":"locate-object","object":"blue gem","roi":[2,3,6,7],"relation":"LEFT@1, BOTTOM@2"}` + fmt.Sprintf(" Use a short English visual noun (color + item only). To scope ordering to a region, give optional roi covering the WHOLE region [left,top,right,bottom] in inclusive %[1]dx%[1]d cells (1..%[1]d from top left), or describe an optional container by side and shape. Omit both for full screen. Optional relation is text: DIRECTION@level. @1 selects the extreme column (LEFT/RIGHT) or row (TOP/BOTTOM). @2 breaks ties on the other axis if requested. Without relation use highest score.", GridSize)
		case VLM:
			s += "\nVisual description: " + `{"tool":"locate-vlm","target":"small red button below the title"}`
		}
	}
	return s
}

type Request struct {
	Tool      string   `json:"tool"`
	Text      string   `json:"text,omitempty"`
	Container string   `json:"container,omitempty"`
	Object    string   `json:"object,omitempty"`
	Target    string   `json:"target,omitempty"`
	ROI       []int    `json:"roi,omitempty"`
	Relation  Relation `json:"relation,omitempty"`
}

// Relation is written as direction@priority text. Older recordings used JSON arrays.
type Relation []string

func (r Relation) MarshalJSON() ([]byte, error) {
	return json.Marshal(strings.Join(r, ", "))
}

func (r *Relation) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '[' {
		return json.Unmarshal(data, (*[]string)(r))
	}
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	*r = strings.Fields(strings.NewReplacer(",", " ", "，", " ").Replace(text))
	return nil
}

var ErrRequest = errors.New("LOCATE_INVALID_REQUEST")
var ErrDisabled = errors.New("LOCATE_TOOL_DISABLED")
var ErrProtocol = errors.New("LOCATE_WORKER_PROTOCOL")

func (t Tools) Parse(s string) (Request, error) {
	var r Request
	if t.VLMOnly() && !strings.HasPrefix(s, "{") && strings.TrimSpace(s) != "" {
		return Request{Tool: VLM, Target: s}, nil
	}
	b := []byte(s)
	var fields map[string]json.RawMessage
	if strictjson.Validate(b) != nil || json.Unmarshal(b, &fields) != nil || json.Unmarshal(fields["tool"], &r.Tool) != nil {
		return Request{}, ErrRequest
	}
	// An unusable object ROI has no effect on the request.
	if r.Tool == Object {
		var roi []int
		if json.Unmarshal(fields["roi"], &roi) == nil && validObjectROI(roi) {
			r.ROI = roi
		}
		delete(fields, "roi")
	}
	for k, v := range fields {
		switch k {
		case "tool":
		case "roi":
			if r.Tool != Text || json.Unmarshal(v, &r.ROI) != nil || !validROI(r.ROI) {
				return Request{}, ErrRequest
			}
		case "relation":
			if r.Tool != Object || json.Unmarshal(v, &r.Relation) != nil || len(r.Relation) < 1 || len(r.Relation) > 2 {
				return Request{}, ErrRequest
			}
		case "target":
			if r.Tool != VLM || json.Unmarshal(v, &r.Target) != nil {
				return Request{}, ErrRequest
			}
		case "text":
			if r.Tool != Text || json.Unmarshal(v, &r.Text) != nil {
				return Request{}, ErrRequest
			}
		case "container":
			if r.Tool != Object || json.Unmarshal(v, &r.Container) != nil {
				return Request{}, ErrRequest
			}
			r.Container = strings.TrimSpace(r.Container)
		case "object":
			if r.Tool != Object || json.Unmarshal(v, &r.Object) != nil {
				return Request{}, ErrRequest
			}
		default:
			return Request{}, ErrRequest
		}
	}
	if !slices.Contains(t.Effective(), r.Tool) {
		return Request{}, ErrDisabled
	}
	label := r.Object + r.Text + r.Target
	if strings.TrimSpace(label) == "" || strings.ContainsAny(label, "\r\n\x00") {
		return Request{}, ErrRequest
	}
	if _, err := r.directions(); err != nil {
		return Request{}, err
	}
	return r, nil
}

// Keep the original labels for the journal. Legacy arrays use their list order.
func (r Request) directions() ([]string, error) {
	if len(r.Relation) > 2 {
		return nil, ErrRequest
	}
	ordered := slices.Clone(r.Relation)
	var ranks [2]string
	for i, label := range r.Relation {
		d, rank, tagged := strings.Cut(label, "@")
		if !slices.Contains([]string{"TOP", "BOTTOM", "LEFT", "RIGHT"}, d) {
			return nil, ErrRequest
		}
		if tagged {
			if rank != "1" && !(rank == "2" && len(r.Relation) == 2) {
				return nil, ErrRequest
			}
			ranks[i] = rank
		}
		ordered[i] = d
	}
	if ranks[0] != "" && ranks[0] == ranks[1] {
		return nil, ErrRequest
	}
	// A single explicit priority also determines the other direction's slot.
	if ranks[0] == "2" || ranks[1] == "1" {
		slices.Reverse(ordered)
	}
	if len(r.Relation) == 2 && horizontal(ordered[0]) == horizontal(ordered[1]) {
		return nil, ErrRequest
	}
	return ordered, nil
}

func validROI(roi []int) bool {
	return len(roi) == 2 && roi[0] >= 1 && roi[0] <= GridSize && roi[1] >= 1 && roi[1] <= GridSize
}

func validObjectROI(roi []int) bool {
	return validROI(roi) || len(roi) == 4 && validROI(roi[:2]) && validROI(roi[2:]) && roi[0] <= roi[2] && roi[1] <= roi[3]
}

// Object geometry stays in native pixels. SAM always sees the pinned full frame.
func (r Request) objectRegion(w, h int) [4]int {
	if !validObjectROI(r.ROI) {
		return [4]int{0, 0, w, h}
	}
	end := r.ROI[len(r.ROI)-2:]
	return [4]int{(r.ROI[0] - 1) * w / GridSize, (r.ROI[1] - 1) * h / GridSize, end[0] * w / GridSize, end[1] * h / GridSize}
}

func horizontal(d string) bool { return d == "LEFT" || d == "RIGHT" }

type Box struct {
	Bounds [4]float64 `json:"bounds"`
	Score  float64    `json:"score"`
}

type Result struct {
	ContainerModel string   `json:"containerModel,omitempty"`
	Containers     []Box    `json:"containers,omitempty"`
	Boxes          []Box    `json:"boxes"`
	Miss           string   `json:"miss,omitempty"`
	Model          string   `json:"model"`
	Viewports      [][4]int `json:"viewports"`
}

type Miss string

func (m Miss) Error() string { return string(m) }

func (r Request) Viewport(w, h int) [4]int {
	if r.Tool != Text || len(r.ROI) == 0 {
		return [4]int{0, 0, w, h}
	}
	x, y := r.ROI[0], r.ROI[1]
	// Pad OCR by an eighth of a cell for labels crossing grid boundaries.
	dx, dy := w/(GridSize*8), h/(GridSize*8)
	return [4]int{max(0, (x-1)*w/GridSize-dx), max(0, (y-1)*h/GridSize-dy), min(w, x*w/GridSize+dx), min(h, y*h/GridSize+dy)}
}

func (b Box) axis(d string) float64 {
	i := 1
	if horizontal(d) {
		i = 0
	}
	sign := 1.
	if d == "BOTTOM" || d == "RIGHT" {
		sign = -1
	}
	return sign * (b.Bounds[i] + b.Bounds[i+2]) / 2
}

func (b Box) valid(w, h int) bool {
	l, t, x, y := b.Bounds[0], b.Bounds[1], b.Bounds[2], b.Bounds[3]
	return 0 <= l && l < x && x <= float64(w) && 0 <= t && t < y && y <= float64(h) && b.Score >= 0 && b.Score <= 1
}

func (b Box) containsCenter(item Box) bool {
	x, y := item.axis("LEFT"), item.axis("TOP")
	return b.Bounds[0] <= x && x <= b.Bounds[2] && b.Bounds[1] <= y && y <= b.Bounds[3]
}

func (r Request) Center(v Result, w, h int) (int, int, error) {
	if v.Miss != "" {
		if len(v.Boxes) != 0 || r.Tool != Text || !slices.Contains([]string{"TEXT_NOT_FOUND", "TEXT_CLIPPED", "TEXT_LOW_CONFIDENCE", "TEXT_AMBIGUOUS", "TEXT_POI_TOO_DENSE", "TEXT_MOVED"}, v.Miss) {
			return 0, 0, ErrProtocol
		}
		return 0, 0, Miss(v.Miss)
	}
	if r.Tool == Text && len(v.Boxes) != 1 {
		return 0, 0, ErrProtocol
	}
	var container Box
	if r.Tool == Object && r.Container != "" {
		for _, b := range v.Containers {
			if !b.valid(w, h) {
				return 0, 0, ErrProtocol
			}
			if b.Score > container.Score {
				container = b
			}
		}
		if container.Score <= 0.30 {
			return 0, 0, Miss("CONTAINER_NOT_FOUND")
		}
	}
	region := r.objectRegion(w, h)
	var boxes []Box
	for _, b := range v.Boxes {
		if !b.valid(w, h) {
			return 0, 0, ErrProtocol
		}
		if r.Tool == Object {
			cx, cy := int(b.axis("LEFT")), int(b.axis("TOP"))
			inside := cx >= region[0] && cy >= region[1] && cx < region[2] && cy < region[3]
			if b.Score <= 0.30 || !inside || (container.Score != 0 && !container.containsCenter(b)) {
				continue
			}
		}
		boxes = append(boxes, b)
	}
	if len(boxes) == 0 {
		return 0, 0, Miss("OBJECT_NOT_FOUND")
	}
	directions, err := r.directions()
	if err != nil {
		return 0, 0, err
	}
	for i, d := range directions {
		extreme := math.Inf(1)
		for _, b := range boxes {
			extreme = min(extreme, b.axis(d))
		}
		var band float64
		if i+1 < len(directions) {
			// Group aligned detections by half the median object extent on this axis.
			k := 1
			if horizontal(d) {
				k = 0
			}
			var sizes []float64
			for _, b := range boxes {
				sizes = append(sizes, b.Bounds[k+2]-b.Bounds[k])
			}
			slices.Sort(sizes)
			band = sizes[len(sizes)/2] / 2
		}
		boxes = slices.DeleteFunc(boxes, func(b Box) bool { return b.axis(d) > extreme+band })
	}
	best := boxes[0]
	for _, b := range boxes[1:] {
		if b.Score > best.Score {
			best = b
		}
	}
	return int(best.axis("LEFT")), int(best.axis("TOP")), nil
}
