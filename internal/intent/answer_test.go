package intent

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func fixtureAnswer() (Answer, Notice) {
	p := fixture()
	n := Notice{press: p, State: "ready", Batch: newID(), frame: Frame{ID: newID(), Pressed: p.At.UnixMilli(), Width: 1920, Height: 1080}}
	return Answer{Version: 1, Stage: "final", Sequence: 5, Route: p.Profile.Route, Batch: n.Batch, Image: n.frame.ID, At: p.At.UnixMilli(), Position: []int{12, 82}, Summary: "先保留這件，換裝後要補抗性。", Tags: []Tag{{Label: "抗性加成", Box: []int{30, 120, 225, 168}}}}, n
}

func TestAnswerProvenanceAndLimits(t *testing.T) {
	for name, change := range map[string]func(*Answer, *Notice){
		"version":    func(a *Answer, n *Notice) { a.Version++ },
		"route":      func(a *Answer, n *Notice) { a.Route = newID() },
		"batch":      func(a *Answer, n *Notice) { a.Batch = newID() },
		"last_image": func(a *Answer, n *Notice) { a.Image = newID() },
		"queued":     func(a *Answer, n *Notice) { n.State = "open" },
		"expired":    func(a *Answer, n *Notice) { a.At -= 15001 },
		"future":     func(a *Answer, n *Notice) { a.At += 5001 },
		"bad_press":  func(a *Answer, n *Notice) { n.frame.Pressed++ },
		"long":       func(a *Answer, n *Notice) { a.Summary = strings.Repeat("七", 181) },
		"bidi":       func(a *Answer, n *Notice) { a.Summary = "a\u202Eb" },
		"nul":        func(a *Answer, n *Notice) { a.Tags[0].Label = "ok\x00" },
		"length":     func(a *Answer, n *Notice) { a.Position = []int{200} },
		"range":      func(a *Answer, n *Notice) { a.Position = []int{1001, 0} },
		"small":      func(a *Answer, n *Notice) { a.Tags[0].Box = []int{30, 20, 32, 62} },
		"inverted":   func(a *Answer, n *Notice) { a.Tags[0].Box = []int{30, 20, 8, 62} },
		"size":       func(a *Answer, n *Notice) { a.Tags[0].Box = []int{0, 0, 1000, 900} },
		"limit":      func(a *Answer, n *Notice) { a.Tags = slices.Repeat(a.Tags, 4) },
	} {
		a, n := fixtureAnswer()
		if !a.valid(n, n.press.Profile, n.press.At) {
			t.Fatal("rejected valid answer")
		}
		change(&a, &n)
		if a.valid(n, n.press.Profile, n.press.At) {
			t.Errorf("accepted %s", name)
		}
	}
}
func TestLatestNotice(t *testing.T) {
	w := newRecorder(t)
	var last Notice
	w.notify = func(n Notice) { last = n }
	p := fixture()
	p.Serial = 1
	check(t, w.add(p, sample(p), nil))
	p.Serial++
	p.At = p.At.Add(350 * time.Millisecond)
	check(t, w.add(p, sample(p), nil))
	check(t, w.seal())
	if last.State != "ready" || last.press.Serial != 2 || last.frame.ID != w.store.last().Frames[1].ID || last.rule != sample(p).Rule {
		t.Fatal("not the last key of this comparison")
	}
}
func TestAnswerTimeWindow(t *testing.T) {
	a, n := fixtureAnswer()
	a.Tags = nil
	if !a.valid(n, n.press.Profile, n.press.At.Add(time.Second)) {
		t.Fatal("plain reply")
	}
}

func TestStreamingOrderAndCompletion(t *testing.T) {
	a, n := fixtureAnswer()
	a.Tags = nil
	a.Stage = "partial"
	if !a.valid(n, n.press.Profile, n.press.At) || !a.newer(a.Batch, "viewing", 2) || !a.newer(a.Batch, "partial", 4) {
		t.Fatal("dropped a valid update")
	}
	for _, stage := range []string{"partial", "final", "interrupted"} {
		if a.newer(a.Batch, stage, 5) || a.newer(a.Batch, stage, 6) {
			t.Fatal("duplicate or late update")
		}
	}
	if a.newer(a.Batch, "final", 3) {
		t.Fatal("reopened a completed answer")
	}
	a.Stage = "accepted"
	if a.newer(a.Batch, "partial", 2) {
		t.Fatal("regression")
	}
	a.Stage = "final"
	if !a.newer(a.Batch, "partial", 4) {
		t.Fatal("dropped final")
	}
	a.Stage = "partial"
	a.Tags = []Tag{{Label: "fake", Box: []int{0, 0, 25, 25}}}
	if a.valid(n, n.press.Profile, n.press.At) {
		t.Fatal("draft tags must not render")
	}
	a.Tags = nil
	a.Stage = "saved"
	if a.valid(n, n.press.Profile, n.press.At) {
		t.Fatal("remote spoofed local state")
	}
}

func TestAnswerCommitsExactScene(t *testing.T) {
	a, n := fixtureAnswer()
	raw := []byte(`<overlay x="590" y="20"><text>裝上後再看防禦</text><arrow x1="600" y1="120" x2="540" y2="170">防禦</arrow></overlay>`)
	a.LayoutSHA = fmt.Sprintf("%x", sha256.Sum256(raw))
	if err := a.attach(append(raw, ' ')); err == nil || a.Summary == "裝上後再看防禦" {
		t.Fatal("accepted a different scene")
	}
	if err := a.attach(raw); err != nil || !a.valid(n, n.press.Profile, n.press.At) ||
		a.Summary != "裝上後再看防禦" || !slices.Equal(a.Position, []int{590, 20}) || len(a.Tags) != 1 || !a.Tags[0].Arrow {
		t.Fatalf("valid scene did not replace prior fields: %v", err)
	}
	invalid := []byte(`<overlay><run/></overlay>`)
	a.LayoutSHA = fmt.Sprintf("%x", sha256.Sum256(invalid))
	if err := a.attach(invalid); err == nil {
		t.Fatal("accepted non-display XML with a correct digest")
	}
}
