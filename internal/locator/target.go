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
	Point    = "point"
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
		if v != Text && v != Object && v != VLM && v != Point || slices.Contains(t[:i], v) {
			return errors.New("invalid or duplicate locator")
		}
	}
	return nil
}

func (t Tools) VLMOnly() bool { return len(t) == 1 && t[0] == VLM }

func (t Tools) Policy() string {
	return "\nEach pointer target (including both DRAG endpoints) is one JSON object. Choose one enabled tool per target. No coordinates." + t.ArgumentPolicy()
}

func (t Tools) ArgumentPolicy() string {
	var s strings.Builder
	s.WriteString("\n依能區分目標的可見特徵選擇定位工具。若回饋明確指出定位失敗且操作未送出，依新畫面重新評估目標特徵與工具選擇。")
	for _, tool := range t.Effective() {
		switch tool {
		case Point:
			s.WriteString(`
point　直接指定整張畫面上的操作點。x、y 是 0 到 999（含端點）的整數，左上角為 (0,0)，右下角為 (999,999)，向右 x 增加，向下 y 增加。兩軸分別按全圖寬、高換算，不填像素或網格編號。
{"tool":"point","x":500,"y":500}`)
		case Text:
			fmt.Fprintf(&s, `
locate-text　靠文字、字母或數字辨認目標時使用，包括按鈕、選單和圖示上的標籤。text 只抄畫面原文，保留縮寫，不加物件名稱。
roi 必填，使用全圖 %[1]d×%[1]d 網格 [column,row]，由左到右、由上到下各從 1 到 %[1]d，左上角為 [1,1]。
{"tool":"locate-text","text":"OK","roi":[2,4]}`, GridSize)
		case Object:
			s.WriteString(`
locate-object　遮住文字後仍能靠外形、顏色或圖案辨認目標時使用。SAM3 只收到 object 和整張畫面。
object 用簡短英文描述單個目標，優先寫可見顏色和形狀，如 blue oval、red circle。省略容器名、方位、標籤文字和功能名稱。若中心明顯以單色為主，可用 jewel with blue center 核對中心主色（red、green、blue、cyan、magenta、yellow）。
container 必填，用一個英文名詞描述包住目標的容器，如 panel、box、grid。找網格中的單格時，若該格看起來是黑色方塊，填 object="black square"、container="grid"。把 grid 寫進 object 容易框住整片網格。
position 填容器中心在整張畫面的九宮格方位，從 top left、top、top right、left、center、right、bottom left、bottom、bottom right 選一個。
relation 可省略，預設取最高分。單一方向用 @1 選最左、最右、最上或最下（LEFT、RIGHT、TOP、BOTTOM）。若並列，可加另一軸的 @2。兩軸同級時（如 TOP@1, RIGHT@1 或 TOP@2, RIGHT@2），按容器寬高分別換算距離，選最靠近指定角落的物件。
{"tool":"locate-object","object":"black square","container":"grid","position":"left","relation":"LEFT@1, BOTTOM@2"}`)
		case VLM:
			s.WriteString(`
locate-vlm　需要結合畫面語意、複雜空間關係或多個視覺線索才能辨認目標時使用。target 用一句能獨立定位的描述，寫明目標與附近參照物的關係。
{"tool":"locate-vlm","target":"empty space between the two panels"}`)
		}
	}
	return s.String()
}

type Request struct {
	Tool      string   `json:"tool"`
	X         *int     `json:"x,omitempty"`
	Y         *int     `json:"y,omitempty"`
	Text      string   `json:"text,omitempty"`
	Container string   `json:"container,omitempty"`
	Position  string   `json:"position,omitempty"`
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
	if r.Tool == Point {
		if len(fields) != 3 || json.Unmarshal(fields["x"], &r.X) != nil || json.Unmarshal(fields["y"], &r.Y) != nil ||
			r.X == nil || r.Y == nil || *r.X < 0 || *r.X > 999 || *r.Y < 0 || *r.Y > 999 {
			return Request{}, ErrRequest
		}
		if !slices.Contains(t, Point) {
			return Request{}, ErrDisabled
		}
		return r, nil
	}
	// Ignore legacy object regions. Only OCR uses grid coordinates.
	if r.Tool == Object {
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
		case "position":
			if r.Tool != Object || json.Unmarshal(v, &r.Position) != nil {
				return Request{}, ErrRequest
			}
			r.Position = strings.ToLower(strings.Join(strings.Fields(r.Position), " "))
			if _, ok := positionAnchors[r.Position]; !ok {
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
	if !r.hasRequiredScope() {
		return Request{}, ErrRequest
	}
	label := r.Object + r.Text + r.Target
	if strings.TrimSpace(label) == "" || strings.ContainsAny(label, "\r\n\x00") {
		return Request{}, ErrRequest
	}
	if _, _, err := r.directions(); err != nil {
		return Request{}, err
	}
	return r, nil
}

// Keep the original labels for the journal. Legacy arrays use their list order.
func (r Request) directions() (directions []string, joint bool, err error) {
	if len(r.Relation) > 2 {
		return nil, false, ErrRequest
	}
	ordered := slices.Clone(r.Relation)
	var ranks [2]string
	for i, label := range r.Relation {
		d, rank, tagged := strings.Cut(label, "@")
		if !slices.Contains([]string{"TOP", "BOTTOM", "LEFT", "RIGHT"}, d) {
			return nil, false, ErrRequest
		}
		if tagged {
			if rank != "1" && !(rank == "2" && len(r.Relation) == 2) {
				return nil, false, ErrRequest
			}
			ranks[i] = rank
		}
		ordered[i] = d
	}
	joint = ranks[0] != "" && ranks[0] == ranks[1]
	// A single explicit priority also determines the other direction's slot.
	if !joint && (ranks[0] == "2" || ranks[1] == "1") {
		slices.Reverse(ordered)
	}
	if len(r.Relation) == 2 && horizontal(ordered[0]) == horizontal(ordered[1]) {
		return nil, false, ErrRequest
	}
	return ordered, joint, nil
}

func (r Request) hasRequiredScope() bool {
	switch r.Tool {
	case Text:
		return validROI(r.ROI)
	case Object:
		return strings.TrimSpace(r.Container) != "" && !strings.ContainsAny(r.Container, "\r\n\x00")
	default:
		return true
	}
}

func validROI(roi []int) bool {
	return len(roi) == 2 && roi[0] >= 1 && roi[0] <= GridSize && roi[1] >= 1 && roi[1] <= GridSize
}

func horizontal(d string) bool { return d == "LEFT" || d == "RIGHT" }

type Box struct {
	Bounds [4]float64 `json:"bounds"`
	Score  float64    `json:"score"`
}

// Normalized anchors in the full frame, independent of its aspect ratio.
var positionAnchors = map[string][2]float64{
	"top left": {.25, .25}, "top": {.5, .25}, "top right": {.75, .25},
	"left": {.25, .5}, "center": {.5, .5}, "right": {.75, .5},
	"bottom left": {.25, .75}, "bottom": {.5, .75}, "bottom right": {.75, .75},
}

type Result struct {
	CenterColor       string   `json:"centerColor,omitempty"`
	ColorRejected     []Box    `json:"colorRejected,omitempty"`
	SelectedContainer *int     `json:"selectedContainer,omitempty"` // Zero-based index into Containers, set by Go.
	ContainerModel    string   `json:"containerModel,omitempty"`
	Containers        []Box    `json:"containers,omitempty"`
	Boxes             []Box    `json:"boxes"`
	Miss              string   `json:"miss,omitempty"`
	Model             string   `json:"model"`
	Viewports         [][4]int `json:"viewports"`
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
	return r.Resolve(&v, w, h)
}

// Resolve records the selected container even when no object matches.
func (r Request) Resolve(v *Result, w, h int) (int, int, error) {
	v.SelectedContainer = nil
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
		anchor, positioned := positionAnchors[r.Position]
		if r.Position != "" && !positioned {
			return 0, 0, ErrRequest
		}
		bestDistance := math.Inf(1)
		for i, b := range v.Containers {
			if !b.valid(w, h) {
				return 0, 0, ErrProtocol
			}
			if b.Score <= .30 {
				continue
			}
			// With no position every distance ties, preserving legacy score order.
			distance := 0.0
			if positioned {
				dx := b.axis("LEFT")/float64(w) - anchor[0]
				dy := b.axis("TOP")/float64(h) - anchor[1]
				distance = dx*dx + dy*dy
			}
			if distance < bestDistance || (distance == bestDistance && b.Score > container.Score) {
				bestDistance, container = distance, b
				v.SelectedContainer = &i
			}
		}
		if v.SelectedContainer == nil {
			return 0, 0, Miss("CONTAINER_NOT_FOUND")
		}
	}
	var boxes []Box
	for _, b := range v.Boxes {
		if !b.valid(w, h) {
			return 0, 0, ErrProtocol
		}
		if r.Tool == Object {
			if b.Score <= 0.30 || (container.Score != 0 && !container.containsCenter(b)) {
				continue
			}
		}
		boxes = append(boxes, b)
	}
	if len(boxes) == 0 {
		return 0, 0, Miss("OBJECT_NOT_FOUND")
	}
	directions, joint, err := r.directions()
	if err != nil {
		return 0, 0, err
	}
	if joint {
		if v.SelectedContainer == nil {
			return 0, 0, ErrRequest
		}
		best := nearestCorner(boxes, container, directions)
		return int(best.axis("LEFT")), int(best.axis("TOP")), nil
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

// nearestCorner compares squared distances in the selected container's unit square.
func nearestCorner(boxes []Box, container Box, directions []string) Box {
	x, y := directions[0], directions[1]
	if !horizontal(x) {
		x, y = y, x
	}
	left, top, right, bottom := container.Bounds[0], container.Bounds[1], container.Bounds[2], container.Bounds[3]
	cx, cy := left, top
	if x == "RIGHT" {
		cx = right
	}
	if y == "BOTTOM" {
		cy = bottom
	}
	best := boxes[0]
	bestDistance := math.Inf(1)
	for _, b := range boxes {
		dx := (b.axis("LEFT") - cx) / (right - left)
		dy := (b.axis("TOP") - cy) / (bottom - top)
		distance := dx*dx + dy*dy
		if distance < bestDistance || (distance == bestDistance && b.Score > best.Score) {
			best, bestDistance = b, distance
		}
	}
	return best
}
