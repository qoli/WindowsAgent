package realtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/qwen4"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

var fixtureTask = Task{Goal: "fixture objective", Guide: "Read the display.\nFollow the fixture guide.", Condition: "The visible value is 97."}

type synthetic struct {
	// Short transcripts script Decide and Locate. Supply fixed Stability and Observe answers.
	scriptDecisions, observing bool
	windows                    []qwen4.StabilityWindow
	answers                    []string
	prompts                    []string
	limits                     []int
	seq, epoch                 uint64
	invalid                    chan struct{}
	current                    *evidencereader.Sample
	barriers                   int
	corrupt                    func(*qwen4.Result)
}

var blankFixture = make([]byte, 1000*500*4)

func fixtureSample(seq, epoch uint64, invalid <-chan struct{}) *evidencereader.Sample {
	p := &evidencereader.Sample{Invalid: invalid}
	p.Kind, p.RunID, p.ReaderID, p.Sequence, p.SHA256 = "frame", "evr_test", "evp_test", seq, strings.Repeat("a", 64)
	p.Width, p.Height = 1000, 500
	p.Pixels = blankFixture
	p.Source = &videocapture.Source{PID: 77, Epoch: epoch, RuleStatus: "unmatched", Monitor: "primary", SystemRelativeTime: int64(seq)*100 + 2}
	p.ForegroundExecutable, p.ForegroundPath = "Fixture.exe", `C:\Fixture.exe`
	p.After, p.CaptureStarted100ns = int64(seq)*100, int64(seq)*100+1
	return p
}

func (m *synthetic) sample(after uint64) *evidencereader.Sample {
	if m.invalid == nil {
		m.invalid = make(chan struct{})
	}
	m.seq = max(after, m.seq) + 1
	return fixtureSample(m.seq, m.epoch, m.invalid)
}
func (m *synthetic) Begin(_ context.Context, after uint64) (*evidencereader.Sample, error) {
	m.current = m.sample(after)
	return m.current, nil
}
func (m *synthetic) Latest(_ context.Context, after uint64) (*evidencereader.Sample, error) {
	return m.sample(after), nil
}
func (m *synthetic) Barrier() error { m.barriers++; close(m.invalid); m.invalid = nil; return nil }

func (m *synthetic) result(text string, p *evidencereader.Sample) qwen4.Result {
	h := p.Header
	r := qwen4.Result{Frame: &qwen4.Frame{Handle: fmt.Sprint(p.Sequence), Evidence: &h, Digest: p.SHA256, Width: p.Width, Height: p.Height}, Answer: &qwen4.Answer{Text: text, Metrics: qwen4.Metrics{Tokens: 2, Finish: "stop"}}}
	if m.corrupt != nil {
		m.corrupt(&r)
	}
	return r
}

func (m *synthetic) AskStability(ctx context.Context, frames qwen4.StabilityWindow, prompt string, limit int) (qwen4.Result, error) {
	m.windows = append(m.windows, frames)
	if m.scriptDecisions {
		m.observing = true
		return m.result("READY", m.current), nil
	}
	return m.Ask(ctx, prompt, limit)
}

func (m *synthetic) AskDecision(ctx context.Context, p qwen4.DecisionPrompt, limit int) (qwen4.Result, error) {
	return m.Ask(ctx, p.String(), limit)
}
func (m *synthetic) Ask(_ context.Context, p string, limit int) (qwen4.Result, error) {
	if m.observing {
		m.observing = false
		return m.result("ready", m.current), nil
	}
	m.limits = append(m.limits, limit)
	m.prompts = append(m.prompts, p)
	if len(m.answers) == 0 {
		return qwen4.Result{}, errors.New("unexpected extra question")
	}
	a := m.answers[0]
	m.answers = m.answers[1:]
	return m.result(a, m.current), nil
}

func allowBoundary(context.Context, Stage, *evidencereader.Sample, Proposal) error { return nil }
func recorded(Submission) error                                                    { return nil }
func fixtureSession(t *testing.T, answers ...string) (*Session, *synthetic) {
	t.Helper()
	m := &synthetic{answers: answers, epoch: 1, scriptDecisions: true}
	s, err := NewSession(fixtureTask, m)
	if err != nil {
		t.Fatal(err)
	}
	// This fixture replays the explicit VLM-only protocol.
	s.locators = []string{"locate-vlm"}
	return s, m
}

func successful(_ context.Context, c Call, accepted func(Submission) error) (Receipt, error) {
	a := Submission{c, "act_" + c.ID}
	return Receipt{a, "COMPLETED"}, accepted(a)
}

func TestModelOwnedRecoveryAndDone(t *testing.T) {
	// A deterministic transcript tests transport and memory only.
	// No fixture answer is inferred from pixels by the host.
	ctx := context.Background()
	s, m := fixtureSession(t, "CLICK digit six", "[600,0]", "CLICK Backspace", "10,500", "CLICK digit nine", "900,30", "CLICK digit seven", "700,10", "DONE")
	for i, target := range []string{"digit six", "Backspace", "digit nine", "digit seven"} {
		turn, err := s.Next(ctx, allowBoundary)
		if err != nil || turn.Op != Click || turn.Target != target || len(turn.Branches) != 4 {
			t.Fatalf("turn %d: %+v %v", i, turn, err)
		}
		policy, locate := m.prompts[2*i], m.prompts[2*i+1]
		if turn.Branches[2].Stage != Decide || !strings.Contains(policy, fixtureTask.Guide) || locate != locatePrompt(target) || !strings.Contains(policy, fixtureTask.Goal) || !strings.Contains(policy, "Follow the fixture guide.") {
			t.Fatal("cross-branch leak")
		}
		if i == 0 && strings.Contains(policy, "Backspace") {
			t.Fatal("injected correction")
		}
		if i == 1 && (!strings.Contains(policy, "digit six") || !strings.Contains(policy, "acknowledged, effect unverified") || !strings.Contains(policy, `"observed":"ready"`)) {
			t.Fatal("lost recovery evidence")
		}
		guard := m.sample(turn.Frame.Sequence)
		call, err := s.Send(ctx, turn.ID, guard, successful, recorded)
		if err != nil || call.Op != Click || call.Point != turn.Point {
			t.Fatal(err)
		}
		receipt, err := s.Receive()
		if err != nil || receipt.Call != call || m.barriers != i+1 {
			t.Fatal(err)
		}
	}
	done, err := s.Next(ctx, allowBoundary)
	if err != nil || done.Op != Done || len(done.Branches) != 3 {
		t.Fatal("premature success")
	}
	if s.Done(done.ID) != nil || s.Done(done.ID) != ErrClosed {
		t.Fatal("DONE must be terminal")
	}
}

func TestMemoryIsBoundedAndScoped(t *testing.T) {
	ctx := context.Background()
	s, m := fixtureSession(t)
	for i := 0; i < 8; i++ {
		m.answers = []string{"WAIT"}
		turn, err := s.Next(ctx, allowBoundary)
		if err != nil || s.Wait(turn.ID) != nil {
			t.Fatal("wait failed", err)
		}
	}
	last := m.prompts[len(m.prompts)-1]
	if len(s.history) != 8 || strings.Count(last, "waited, no input") != 7 || !strings.Contains(last, "waited, no input") {
		t.Fatal("lost earlier observations")
	}
	m.epoch += 2
	m.answers = []string{"RIGHT other", "1,2", "HANDOFF"}
	turn, err := s.Next(ctx, allowBoundary)
	if err != nil || s.Veto(turn.ID) != nil {
		t.Fatal(err)
	}
	policy := m.prompts[len(m.prompts)-2]
	if strings.Count(policy, "waited, no input") != 8 || !strings.Contains(policy, fixtureTask.Goal) {
		t.Fatal("epoch erased task history")
	}
	handoff, err := s.Next(ctx, allowBoundary)
	if err != nil || s.Handoff(handoff.ID) != nil || !strings.Contains(m.prompts[len(m.prompts)-1], "blocked, not sent") {
		t.Fatal("lost veto")
	}
	if _, err = s.Next(ctx, allowBoundary); err != ErrClosed {
		t.Fatal("reopened handoff")
	}
}

func TestBoundariesAndInvalidAnswers(t *testing.T) {
	ctx := context.Background()
	for i, b := range []Stage{Decide, Locate} {
		s, m := fixtureSession(t, "CLICK b", "1,2")
		_, err := s.Next(ctx, func(_ context.Context, stage Stage, _ *evidencereader.Sample, _ Proposal) error {
			if stage == b {
				return ErrSuperseded
			}
			return nil
		})
		if err != ErrSuperseded || len(m.prompts) != i+1 || s.pending != nil || len(s.history) != 0 {
			t.Fatalf("invalid boundary %s %v", b, err)
		}
	}
	if _, err := parseDecision("CLICK <label> " + strings.Repeat("x", 141)); err != nil {
		t.Fatal(err)
	}
	for _, reply := range []string{"click a", "Right  menu", "wait", "press\t Key_I", "click  Key_LeftShift button"} {
		if _, err := parseDecision(reply); err != nil {
			t.Fatal(reply, err)
		}
	}
	for _, o := range []string{"CLICK", "RIGHT ", "DONE now", "CLICK t\nWAIT", "KEY b", "CLICK a|b", "LEFT", "modclick  LEFT Key_LeftShift item"} {
		if _, err := parseDecision(o); err != ErrOutput {
			t.Fatal("accepted", o)
		}
	}
	for _, o := range []string{"12.1,1", "1000,999", "1,2\n3,4", "<x>", "[1,2", "[[1,2]]", "-1,900"} {
		if _, err := parsePoint(o, 200, 90); err != ErrPoint {
			t.Fatal("accepted", o)
		}
	}
	if p, err := parsePoint("(999， 500)", 2560, 1440); err != nil || p != (Point{2559, 720}) {
		t.Fatal(p, err)
	}
	point, err := parsePoint("[999, 500]", 2560, 1440)
	if err != nil || point != (Point{2559, 720}) {
		t.Fatal(point, err)
	}
	s, m := fixtureSession(t, "DONE")
	m.corrupt = func(r *qwen4.Result) { r.Frame.Evidence.Sequence++ }
	if _, err := s.Next(ctx, allowBoundary); err != ErrFrame {
		t.Fatal(err)
	}
	if _, err := s.Next(ctx, allowBoundary); err != ErrClosed {
		t.Fatal("retried broken generation")
	}
}

func TestImageReuseProvenanceAfterReceipt(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"same", "guard", "other-epoch", "missing-source", "second-branch", "wrong-digest"} {
		t.Run(mode, func(t *testing.T) {
			s, m := fixtureSession(t, "CLICK blue", "500,500", "WAIT")
			turn, err := s.Next(ctx, allowBoundary)
			if err != nil {
				t.Fatal(err)
			}
			guard := m.sample(turn.Frame.Sequence)
			if _, err := s.Send(ctx, turn.ID, guard, successful, recorded); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Receive(); err != nil {
				t.Fatal(err)
			}
			if mode == "other-epoch" {
				m.epoch++
			}
			if mode == "second-branch" {
				m.answers = []string{"CLICK blue", "500,500"}
			}
			m.corrupt = func(r *qwen4.Result) {
				if mode == "second-branch" && r.Answer.Text != "500,500" {
					return
				}
				m.corrupt = nil
				r.Answer.Reused = 528
				r.ReusedImage = turn.Frame.Sequence
				switch mode {
				case "guard":
					r.ReusedImage = guard.Sequence
				case "missing-source":
					r.ReusedImage = 0
				case "wrong-digest":
					r.Frame.Digest = "different"
				}
			}
			next, err := s.Next(ctx, allowBoundary)
			if mode != "same" {
				if err != ErrFrame {
					t.Fatalf("accepted bad reuse: %v", err)
				}
				return
			}
			if err != nil || next.Op != Wait || next.Frame.Sequence <= guard.Sequence || next.Branches[0].ReusedImage != turn.Frame.Sequence {
				t.Fatalf("lost fresh reading after receipt: %v", err)
			}
		})
	}
}

func TestTaskGuideValidation(t *testing.T) {
	s, m := fixtureSession(t)
	s.task.Guide = "Open the menu."
	if p, err := s.decisionPrompt("screen"); err != nil || !strings.Contains(p, s.task.Guide) {
		t.Fatal(p, err)
	}
	for _, bad := range []Task{{}, {Goal: "missing", Guide: "read\nbody"}} {
		if _, err := NewSession(bad, m); err != ErrTask {
			t.Fatal(err)
		}
	}
}

func TestDeliveredProgressSurvivesForegroundChange(t *testing.T) {
	s, m := fixtureSession(t, "CLICK new", "100,100")
	s.previous.Epoch = 1
	s.history = []memory{{Decision: Decision{Op: Click, Target: "launch"}, Receipt: acknowledged}, {Receipt: vetoed}}
	m.epoch = 3
	if _, err := s.Next(context.Background(), allowBoundary); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.prompts[0], "launch") || strings.Contains(m.prompts[0], "denied") || !strings.Contains(m.prompts[0], vetoed) || strings.Contains(m.prompts[1], "launch") {
		t.Fatal(m.prompts)
	}
}

func TestLongWaitKeepsActionContext(t *testing.T) {
	s, m := fixtureSession(t)
	s.history = []memory{{Decision: Decision{Op: Click, Target: "launch"}, Receipt: acknowledged}}
	for range 12 {
		m.answers = []string{"WAIT"}
		turn, err := s.Next(context.Background(), allowBoundary)
		if err != nil || s.Wait(turn.ID) != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(m.prompts[len(m.prompts)-1], "launch") {
		t.Fatal("lost input during load")
	}
}

type testCapacity struct{ *synthetic }

func (testCapacity) FitsDecision(p qwen4.DecisionPrompt, n int) bool { return len(p.String()) <= 8192 }
func TestHistoryUsesWorkerContext(t *testing.T) {
	s, m := fixtureSession(t)
	s.stream = testCapacity{m}
	for i := range 100 {
		s.note(Turn{Reading: fmt.Sprintf("observation-%d %s", i, strings.Repeat("x", 100))}, waited)
	}
	p, err := s.decisionPrompt("now")
	if err != nil || len(p) > 8192 || strings.Contains(p, "observation-0 ") || !strings.Contains(p, "observation-99 ") || !strings.Contains(p, waited) {
		t.Fatal(err, len(p))
	}
}

func TestRecentReceiptSurvivesLongArchive(t *testing.T) {
	s, m := fixtureSession(t)
	s.stream = testCapacity{m}
	s.history = []memory{{Decision: Decision{Op: Click, Target: "latest receipt"}, Receipt: acknowledged}}
	for range 200 {
		s.priorInputs = append(s.priorInputs, strings.Repeat("a", 60))
	}
	s.priorInputs = append(s.priorInputs, "recent launch")
	p, err := s.decisionPrompt("visible")
	if err != nil || len(p) > 8192 || !strings.Contains(p, "latest receipt") || !strings.Contains(p, "recent launch") {
		t.Fatal("lost current progress", len(p), err)
	}
}

func TestStabilityAndDecideShareEntireGuideWhileObserveUsesFirstLine(t *testing.T) {
	for _, guide := range []string{"Choose the visible tab.", "First line,\ncontinued here.\n\nConfirm the visible selection."} {
		s, m := fixtureSession(t, "READY", "first", "WAIT", "READY", "second", "HANDOFF")
		m.scriptDecisions = false
		s.task.Guide = guide
		first, _, _ := strings.Cut(guide, "\n")
		for i := 0; i < 2; i++ {
			tr, err := s.Next(context.Background(), allowBoundary)
			if err != nil || len(tr.Branches) != 3 || tr.Branches[0].Stage != Stability || tr.Branches[1].Stage != Observe || tr.Branches[2].Stage != Decide ||
				tr.Reading != []string{"first", "second"}[i] || len(m.prompts) != 3*i+3 || m.prompts[3*i+1] != "Use ONLY this latest screenshot. "+first {
				t.Fatal(tr, err)
			}
			stability := m.prompts[3*i]
			preview, err := (DecisionPreview{Stage: Stability}).Prompt(s.task)
			if err != nil || stability != preview || strings.Count(stability, guide) != 1 ||
				!strings.HasSuffix(stability, guide+"\n\nStability check:\n"+stabilityInstructions) ||
				strings.Contains(stability, fixtureTask.Goal) || strings.Contains(stability, fixtureTask.Condition) ||
				strings.Contains(stability, waited) || strings.Contains(stability, `"observed":`) ||
				tr.Budgets[0].Prompt != stability {
				t.Fatal(err, stability)
			}
			prompt := m.prompts[3*i+2]
			if !strings.Contains(prompt, guide) || !strings.Contains(prompt, fixtureTask.Goal) || !strings.Contains(prompt, fixtureTask.Condition) ||
				!strings.Contains(prompt, "LATEST SCREEN NOW: "+fmt.Sprintf("%q", tr.Reading)) ||
				strings.Contains(prompt, `"observed":"first"`) != (i == 1) || strings.Contains(prompt, waited) != (i == 1) {
				t.Fatal(prompt)
			}
			if i == 0 {
				if err := s.Wait(tr.ID); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func (m *synthetic) Snapshot() (*evidencereader.Sample, <-chan struct{}, error) {
	return nil, nil, nil
}

func TestPointerDescriptionPolicyOnlyInPointerDecisions(t *testing.T) {
	for _, op := range []Operation{Click, Right, Move, Drag, Press} {
		s := Session{locators: []string{"locate-vlm"}, task: fixtureTask, scope: Scope{Operations: []Operation{op}, FullScreen: true}}
		if op == Press {
			s.scope = keysConfig().Scope
		}
		for _, readOnly := range []bool{false, true} {
			s.observeOnly = readOnly
			prompt, err := s.decisionPrompt("visible")
			if err != nil {
				t.Fatal(err)
			}
			for _, cue := range []string{"exact label", "color", "rough screen position", "nearby landmark", "No coordinates."} {
				if strings.Contains(prompt, cue) != (op.Pointer() && !readOnly) {
					t.Fatalf("op=%s readOnly=%t cue=%q: %s", op, readOnly, cue, prompt)
				}
			}
		}
	}
}

func TestDecideDescribesEachDragEndpointForLocate(t *testing.T) {
	const source = "blue tile at upper left below the toolbar"
	const dest = "empty gray slot on the right next to Save"
	s, m := fixtureSession(t, "READY", "two matching tiles", "DRAG "+source+" | "+dest, "100,200", "900,800")
	m.scriptDecisions = false
	s.scope = DesktopScope()
	turn, err := s.Next(context.Background(), allowBoundary)
	if err != nil || turn.Target != source || turn.Destination != dest || len(m.prompts) != 5 ||
		m.prompts[1] != fixtureTask.observePrompt() || !strings.Contains(m.prompts[2], pointerTargetPolicy) ||
		m.prompts[3] != locatePrompt(source) || m.prompts[4] != locatePrompt(dest) {
		t.Fatal(err, m.prompts)
	}
}

func TestPromptKeepsOnlyTargetDescriptions(t *testing.T) {
	s, _ := fixtureSession(t)
	tr := Turn{Sample: fixtureSample(2, 1, nil)}
	tr.Op, tr.Target, tr.Destination = Drag, "source tile", "empty slot"
	tr.Point, tr.To = Point{397, 180}, Point{935, 223}
	s.note(tr, acknowledged)
	for range 2 {
		p, err := s.decisionPrompt("")
		if err != nil || strings.Contains(p, "nativePixels") || strings.Contains(p, "397,180") || strings.Contains(p, "935,223") || !strings.Contains(p, tr.Target) || !strings.Contains(p, tr.Destination) {
			t.Fatal(err, p)
		}
		s.archive(s.history)
		s.history = nil
	}
}

func TestExplicitGrantUsesDispatchRounding(t *testing.T) {
	s, _ := fixtureSession(t)
	s.scope = Scope{Operations: []Operation{Drag}, Region: &Rect{23, 168, 863, 1110}}
	s.frameWidth, s.frameHeight = 2560, 1440
	p, err := s.decisionPrompt("")
	if err != nil || strings.Contains(p, "native pixels") || !strings.Contains(p, "x 9..336, y 117..770") {
		t.Fatal(err, p)
	}
	for i := range 1000 {
		if s.scope.Region.contains(Point{nativeAxis(i, 2560), 200}) != (i >= 9 && i <= 336) || s.scope.Region.contains(Point{100, nativeAxis(i, 1440)}) != (i >= 117 && i <= 770) {
			t.Fatal(i)
		}
	}
}

func TestIndependentObservePrompt(t *testing.T) {
	s, m := fixtureSession(t, "READY", "left label", "WAIT", "READY", "right label", "HANDOFF")
	m.scriptDecisions = false
	s.task.ObservePrompt = "Read the highlighted label.\n\nKeep its position.\n"
	want := s.task.observePrompt()
	if !strings.HasPrefix(want, "Suggest what can advance the goal now") ||
		!strings.HasSuffix(want, "Goal: "+s.task.Goal+"\nObservation guidance:\n"+s.task.ObservePrompt) ||
		strings.Contains(want, s.task.Condition) || strings.Contains(want, s.task.Guide) {
		t.Fatal(want)
	}
	preview, err := (DecisionPreview{Stage: Observe}).Prompt(s.task)
	if err != nil || preview != want {
		t.Fatal(preview, err)
	}
	for i, reading := range []string{"left label", "right label"} {
		tr, err := s.Next(context.Background(), allowBoundary)
		if err != nil || len(m.prompts) != 3*(i+1) || tr.Reading != reading || len(tr.Budgets) != 3 || tr.Budgets[1].Prompt != want {
			t.Fatal(tr, err)
		}
		prompts := m.prompts[3*i:]
		if !strings.Contains(prompts[2], "You may correct or reject it.") || prompts[0] != s.task.stabilityPrompt() || prompts[1] != want || strings.Contains(prompts[2], "Read the highlighted label.") || strings.Contains(prompts[2], "first line was already answered") || !strings.Contains(prompts[2], "Guide:\n"+s.task.Guide) || !strings.Contains(prompts[2], fmt.Sprintf("CURRENT ACTION INTENT: %q", reading)) {
			t.Fatal(prompts)
		}
		if i == 0 {
			if err := s.Wait(tr.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestStagePromptsStayLocalAndMatchPreview(t *testing.T) {
	const from, to = "blue tile", "white slot"
	s, m := fixtureSession(t, "READY", "two items", "DRAG "+from+" | "+to, "100,200", "900,800")
	s.scope = DesktopScope()
	m.scriptDecisions = false
	s.task.StabilityPrompt = "Watch tiles.\n\nIgnore banners."
	s.task.ObservePrompt = "Read labels.\nReport color."
	s.task.DecidePrompt = "Prefer short moves.\nPreserve sorted tiles."
	s.task.LocatePrompt = "Check edges.\nAvoid shadows."
	tr, err := s.Next(context.Background(), allowBoundary)
	if err != nil || len(m.prompts) != 5 || len(tr.Budgets) != 5 {
		t.Fatal(tr, err)
	}
	notes := map[Stage]string{Stability: s.task.StabilityPrompt, Observe: s.task.ObservePrompt, Decide: s.task.DecidePrompt, Locate: s.task.LocatePrompt}
	for i, stage := range []Stage{Stability, Observe, Decide, Locate, Locate} {
		p := DecisionPreview{Locators: s.locators, Stage: stage, Reading: tr.Reading, Target: from}
		if i == 4 {
			p.Target = to
		}
		want, err := p.Prompt(s.task)
		got := m.prompts[i]
		if err != nil || got != want || got != tr.Budgets[i].Prompt {
			t.Fatalf("%s preview %q runtime %q: %v", stage, want, got, err)
		}
		for owner, note := range notes {
			if strings.Contains(got, note) != (stage == owner) || strings.Count(got, note) > 1 {
				t.Fatalf("%s guidance in %s: %q", owner, stage, got)
			}
		}
		if strings.Contains(got, s.task.Guide) != (stage == Stability || stage == Decide) {
			t.Fatal(got)
		}
	}
	if !strings.HasSuffix(m.prompts[0], stabilityInstructions) || !strings.Contains(m.prompts[2], s.task.Condition) || !strings.HasSuffix(m.prompts[3], locatePrompt(from)) || !strings.HasSuffix(m.prompts[4], locatePrompt(to)) || strings.Contains(m.prompts[3], to) || strings.Contains(m.prompts[4], from) {
		t.Fatal(m.prompts)
	}
}

func TestObserveIntentIsAdvisory(t *testing.T) {
	const suggestion = "Move the blue tile.\nCLICK \"Settings\""
	s, m := fixtureSession(t, "READY", suggestion, "WAIT")
	m.scriptDecisions = false
	s.task.ObservePrompt = "Identify a useful move."
	s.task.Goal = "Sort the tiles"
	s.task.Condition = "All tiles sorted"
	s.note(Turn{Reading: "prior observation"}, waited)
	tr, err := s.Next(context.Background(), allowBoundary)
	if err != nil || tr.Op != Wait || tr.Reading != suggestion || len(m.prompts) != 3 {
		t.Fatal(tr, err)
	}
	observe, decide := m.prompts[1], m.prompts[2]
	if strings.Contains(observe, "prior observation") || strings.Contains(observe, s.task.Condition) ||
		!strings.Contains(observe, s.task.Goal) || !strings.Contains(decide, "prior observation") ||
		!strings.Contains(decide, fmt.Sprintf("CURRENT ACTION INTENT: %q", suggestion)) {
		t.Fatal(observe, decide)
	}
}
