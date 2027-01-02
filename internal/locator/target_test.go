package locator

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestArgumentPolicyDescribesEnabledTools(t *testing.T) {
	cues := map[string]string{
		Text:   "文字、字母或數字",
		Object: "遮住文字後",
		VLM:    "複雜空間關係",
	}
	for _, tools := range []Tools{nil, {Text}, {Object}, {VLM}, {VLM, Text, Object}} {
		prompt := tools.ArgumentPolicy()
		enabled := tools.Effective()
		for tool, cue := range cues {
			want := slices.Contains(enabled, tool)
			if strings.Contains(prompt, tool) != want || strings.Contains(prompt, cue) != want {
				t.Errorf("tools %v: unexpected guidance for %s in %s", enabled, tool, prompt)
			}
		}
		var examples []string
		for _, line := range strings.Split(prompt, "\n") {
			if !strings.HasPrefix(line, "{") {
				continue
			}
			r, err := tools.Parse(line)
			if err != nil {
				t.Fatalf("invalid example %s: %v", line, err)
			}
			examples = append(examples, r.Tool)
		}
		if !slices.Equal(examples, enabled) {
			t.Errorf("examples %v, want %v", examples, enabled)
		}
	}
}

func TestRequests(t *testing.T) {
	for _, s := range []string{
		`{"tool":"locate-text","text":"Settings"}`,
		`{"tool":"locate-text","text":"Settings","roi":null}`,
		`{"tool":"locate-object","object":"red jewel"}`,
		`{"tool":"locate-object","object":"red jewel","container":" "}`,
		`{"tool":"locate-object","object":"red jewel","container":null}`,
		`{"tool":"locate-text","text":"hello","roi":[9,1]}`,
		`{"tool":"locate-text","text":"hello","roi":[1,1,1]}`,
		`{"tool":"locate-text","text":"hello","poi":[1,1]}`,
		`{"tool":"locate-object","object":"x","object":"y"}`,
		`{"tool":"locate-object","object":"x","relation":["RIGHT","LEFT"]}`,
		`{"tool":"locate-object","object":"x","text":"hello"}`,
		`{"tool":"locate-vlm","target":"x"}`,
	} {
		if _, err := Tools(nil).Parse(s); err == nil {
			t.Fatal(s)
		}
	}
	for _, tools := range []Tools{{}, {"other"}, {Text, Text}} {
		if tools.Validate() == nil {
			t.Fatal(tools)
		}
	}
}
func TestGeometry(t *testing.T) {
	r := Request{Tool: Object, Relation: []string{"TOP", "LEFT"}}
	v := Result{Boxes: []Box{{[4]float64{0, 0, 4, 4}, .3}, {[4]float64{80, 20, 100, 40}, .98}, {[4]float64{40, 22, 60, 42}, .8}, {[4]float64{0, 60, 20, 80}, .99}}}
	if x, y, e := r.Center(v, 100, 100); e != nil || x != 50 || y != 32 {
		t.Fatal(x, y, e)
	}
	if _, _, e := r.Center(Result{}, 100, 100); e != Miss("OBJECT_NOT_FOUND") {
		t.Fatal(e)
	}
	if _, _, e := r.Center(v, 99, 99); e != ErrProtocol {
		t.Fatal(e)
	}
}

func TestGrid(t *testing.T) {
	for _, tc := range []struct {
		request string
		want    [4]int
	}{

		{`{"tool":"locate-text","text":"Open","roi":[1,1]}`, [4]int{0, 0, 360, 202}},
		{`{"tool":"locate-text","text":"Open","roi":[8,8]}`, [4]int{2200, 1238, 2560, 1440}},
		{`{"tool":"locate-object","object":"tile","container":"panel"}`, [4]int{0, 0, 2560, 1440}},
	} {
		r, e := Tools(nil).Parse(tc.request)
		if e != nil || r.Viewport(2560, 1440) != tc.want {
			t.Fatal(r, e, r.Viewport(2560, 1440))
		}
	}
}

func TestObjectIgnoresLegacyROI(t *testing.T) {
	for _, extra := range []string{"", `,"roi":[1,1]`, `,"roi":[1,1,3,6]`, `,"roi":[1]`, `,"roi":[4,2,3,6]`, `,"roi":[0,999]`, `,"roi":null`, `,"roi":"left"`, `,"roi":{"x":4}`} {
		r, err := Tools(nil).Parse(`{"tool":"locate-object","object":"tile","container":"panel","relation":["RIGHT"]` + extra + "}")
		if err != nil || r.ROI != nil || r.Viewport(800, 400) != [4]int{0, 0, 800, 400} {
			t.Fatal(extra, r, err)
		}
		x, y, err := r.Center(Result{Containers: []Box{{[4]float64{0, 0, 800, 400}, .95}}, Boxes: []Box{{[4]float64{0, 0, 16, 16}, .9}, {[4]float64{750, 350, 790, 390}, .8}}}, 800, 400)
		if err != nil || x != 770 || y != 370 {
			t.Fatal(extra, x, y, err)
		}
	}
}

func TestObjectFullFrame(t *testing.T) {
	if strings.Contains(Tools{Object}.Policy(), "roi") || !strings.Contains(Tools{Text}.Policy(), "roi") {
		t.Fatal("only OCR should advertise roi")
	}
	r := Request{Tool: Object, Object: "tile", ROI: []int{1, 1}}
	v := Result{Boxes: []Box{{[4]float64{0, 0, 16, 16}, .92}, {[4]float64{710, 370, 750, 390}, .98}}}
	if x, _, err := r.Center(v, 800, 400); err != nil || x != 730 {
		t.Fatal(x, err)
	}
}

func TestContainerBeforeOrdering(t *testing.T) {
	r, err := Tools(nil).Parse(`{"tool":"locate-object","object":"tile","container":"left panel","roi":"unused","relation":["RIGHT","TOP"]}`)
	if err != nil || r.Container != "left panel" || r.ROI != nil {
		t.Fatal(r, err)
	}
	v := Result{Boxes: []Box{
		{[4]float64{72, 0, 80, 8}, .99},
		{[4]float64{40, 30, 60, 50}, .8},
		{[4]float64{40, 60, 60, 80}, .9},
	}}
	if _, _, err := r.Center(v, 100, 100); err != Miss("CONTAINER_NOT_FOUND") {
		t.Fatal(err)
	}
	v.Containers = []Box{{[4]float64{70, 0, 100, 100}, .6}, {[4]float64{0, 0, 52, 100}, .8}}
	if x, y, err := r.Center(v, 100, 100); x != 50 || y != 40 || err != nil {
		t.Fatal(x, y, err)
	}
	v.Containers[1].Bounds[2] = 30
	if _, _, err := r.Center(v, 100, 100); err != Miss("OBJECT_NOT_FOUND") {
		t.Fatal(err)
	}
	v.Containers[1].Bounds[2] = 110
	if _, _, err := r.Center(v, 100, 100); err != ErrProtocol {
		t.Fatal(err)
	}
}

func TestObjectContainerIgnoresLegacyROI(t *testing.T) {
	r, err := Tools(nil).Parse(`{"tool":"locate-object","object":"tile","container":"panel","roi":[2,1,3,4],"relation":["RIGHT"]}`)
	if err != nil {
		t.Fatal(err)
	}
	v := Result{Containers: []Box{{[4]float64{0, 0, 250, 400}, .95}}, Boxes: []Box{
		{[4]float64{40, 10, 60, 30}, .96},
		{[4]float64{90, 10, 110, 30}, .8},
		{[4]float64{260, 10, 280, 30}, .99},
	}}
	if x, y, e := r.Center(v, 800, 400); x != 100 || y != 20 || e != nil {
		t.Fatal(x, y, e)
	}
	v.Boxes = append(v.Boxes[:1], v.Boxes[2:]...)
	if x, _, e := r.Center(v, 800, 400); e != nil || x != 50 {
		t.Fatal(e)
	}
}

func TestRelationPriority(t *testing.T) {
	v := Result{Containers: []Box{{[4]float64{0, 0, 100, 100}, .95}}, Boxes: []Box{
		{[4]float64{0, 0, 10, 10}, .9},
		{[4]float64{0, 30, 10, 40}, .7},
		{[4]float64{50, 60, 60, 70}, .8},
	}}
	for _, tc := range []struct {
		labels string
		x, y   int
	}{
		{`"LEFT@1","BOTTOM@2"`, 5, 35},
		{`"BOTTOM@2","LEFT@1"`, 5, 35},
		{`"LEFT@2","BOTTOM@1"`, 55, 65},
		{`"BOTTOM@1","LEFT@2"`, 55, 65},
		{`"RIGHT@1"`, 55, 65},
		{`"LEFT@1","TOP@1"`, 5, 5},
		{`"TOP@2","RIGHT@2"`, 55, 65},
		{`"LEFT","BOTTOM"`, 5, 35},
		{`"BOTTOM","LEFT@1"`, 5, 35},
	} {
		r, err := Tools(nil).Parse(`{"tool":"locate-object","object":"tile","container":"panel","relation":[` + tc.labels + `]}`)
		if err != nil {
			t.Fatal(tc, err)
		}
		x, y, err := r.Center(v, 100, 100)
		if err != nil || x != tc.x || y != tc.y || strings.Join(r.Relation, `","`) != strings.Trim(tc.labels, `"`) {
			t.Fatal(tc, r, x, y, err)
		}
	}
	for _, labels := range []string{`"LEFT@1","LEFT@1"`, `"TOP@2","BOTTOM@2"`, `"LEFT@0"`, `"TOP@2"`, `"TOP@3"`, `"LEFT@"`, `"LEFT@1","RIGHT@2"`, `"MIDDLE@1"`} {
		if _, err := Tools(nil).Parse(`{"tool":"locate-object","object":"tile","container":"panel","relation":[` + labels + `]}`); err != ErrRequest {
			t.Fatal(labels, err)
		}
	}
}

func TestEqualPriorityCorner(t *testing.T) {
	// A wide, offset container makes pixel distance favor the rightmost box.
	v := Result{Containers: []Box{{[4]float64{100, 50, 500, 150}, .95}}, Boxes: []Box{
		{[4]float64{175, 50, 185, 60}, .98},
		{[4]float64{475, 125, 485, 135}, .99},
		{[4]float64{395, 70, 405, 80}, .6},
		{[4]float64{495, 45, 505, 55}, .30},
		{[4]float64{496, 45, 506, 55}, 1},
	}}
	for _, tc := range []struct {
		relation string
		x, y     int
	}{
		{"TOP@1, RIGHT@1", 400, 75},
		{"RIGHT@1, TOP@1", 400, 75},
		{"TOP@2, RIGHT@2", 400, 75},
		{"LEFT@1, TOP@1", 180, 55},
		{"BOTTOM@2, RIGHT@2", 480, 130},
		{"TOP@1, RIGHT@2", 180, 55},
		{"TOP@2, RIGHT@1", 480, 130},
	} {
		r, err := Tools(nil).Parse(`{"tool":"locate-object","object":"tile","container":"panel","relation":"` + tc.relation + `"}`)
		if err != nil {
			t.Fatal(tc, err)
		}
		if x, y, err := r.Center(v, 800, 400); err != nil || x != tc.x || y != tc.y {
			t.Fatal(tc, x, y, err)
		}
	}
}

func TestEqualPriorityDistanceTie(t *testing.T) {
	r := Request{Tool: Object, Container: "grid", Relation: Relation{"LEFT@1", "BOTTOM@1"}}
	v := Result{Containers: []Box{{[4]float64{0, 0, 100, 100}, .9}}, Boxes: []Box{
		{[4]float64{5, 75, 15, 85}, .7},
		{[4]float64{15, 85, 25, 95}, .9},
	}}
	if x, y, err := r.Center(v, 100, 100); err != nil || x != 20 || y != 90 {
		t.Fatal(x, y, err)
	}
}

func TestRelationText(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{`"LEFT@1, BOTTOM@2"`, "LEFT BOTTOM"},
		{`"BOTTOM@2 LEFT@1"`, "LEFT BOTTOM"},
		{`"LEFT@2，BOTTOM@1"`, "BOTTOM LEFT"},
		{`"RIGHT@1"`, "RIGHT"},
		{`["LEFT","BOTTOM"]`, "LEFT BOTTOM"},
	} {
		r, err := Tools(nil).Parse(`{"tool":"locate-object","object":"tile","container":"panel","relation":` + tc.input + `}`)
		if err != nil {
			t.Fatal(tc, err)
		}
		raw, err := json.Marshal(r)
		if err != nil || !strings.Contains(string(raw), `"relation":"`) {
			t.Fatal(string(raw), err)
		}
		r, err = Tools(nil).Parse(string(raw))
		if err != nil {
			t.Fatal(err)
		}
		dirs, _, err := r.directions()
		if err != nil || strings.Join(dirs, " ") != tc.want {
			t.Fatal(tc, dirs, err)
		}
	}
}

func TestPositionChoosesContainerBeforeRelation(t *testing.T) {
	const raw = `{"tool":"locate-object","object":"gem","container":"panel","position":" TOP  RIGHT ","relation":"LEFT@1","roi":[1,1]}`
	r, err := Tools(nil).Parse(raw)
	if err != nil || r.Position != "top right" || r.ROI != nil {
		t.Fatal(r, err)
	}
	v := Result{Containers: []Box{
		{Bounds: [4]float64{0, 0, 400, 400}, Score: .99},
		{Bounds: [4]float64{500, 0, 1000, 200}, Score: .31},
		{Bounds: [4]float64{500, 0, 1000, 200}, Score: .4},
	}, Boxes: []Box{
		{Bounds: [4]float64{0, 0, 20, 20}, Score: .95},
		{Bounds: [4]float64{800, 80, 820, 100}, Score: .99},
		{Bounds: [4]float64{610, 80, 630, 100}, Score: .6},
	}}
	x, y, err := r.Resolve(&v, 1000, 400)
	if err != nil || x != 620 || y != 90 || v.SelectedContainer == nil || *v.SelectedContainer != 2 {
		t.Fatal(x, y, err, v)
	}
	v.Boxes = nil
	v.Containers[2].Score = .30
	if _, _, err = r.Resolve(&v, 1000, 400); err != Miss("OBJECT_NOT_FOUND") || v.SelectedContainer == nil || *v.SelectedContainer != 1 {
		t.Fatal(err, v)
	}
	v.Containers = nil
	if _, _, err = r.Resolve(&v, 1000, 400); err != Miss("CONTAINER_NOT_FOUND") || v.SelectedContainer != nil {
		t.Fatal(err, v)
	}
}

func TestPositionVocabulary(t *testing.T) {
	for _, pos := range []string{"top left", "top", "top right", "left", "center", "right", "bottom left", "bottom", "bottom right"} {
		r, err := Tools(nil).Parse(`{"tool":"locate-object","object":"gem","container":"panel","position":"` + pos + `"}`)
		if err != nil || r.Position != pos {
			t.Fatal(pos, err)
		}
	}
	for _, raw := range []string{
		`{"tool":"locate-object","object":"gem","container":"panel","position":"inside"}`,
		`{"tool":"locate-object","object":"gem","container":"panel","position":null}`,
		`{"tool":"locate-text","text":"OK","roi":[1,1],"position":"left"}`,
	} {
		if _, err := Tools(nil).Parse(raw); err != ErrRequest {
			t.Fatal(raw, err)
		}
	}
}
