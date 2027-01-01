package realtime

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/qwen4"
)

type fakeLive struct {
	*synthetic
	pixels      []byte
	digest      string
	guardChange bool
	revoke      bool
	nextPixels  []byte
	expired     bool
	latestCalls int
	identity    func(*evidencereader.Sample)
}

func (f *fakeLive) frame(p *evidencereader.Sample) *evidencereader.Sample {
	if f.identity != nil {
		f.identity(p)
	}
	p.PulledAt = time.Now()
	p.Pixels = f.pixels
	p.SHA256 = f.digest
	p.Selected = p.Source.SystemRelativeTime
	if f.expired {
		p.PulledAt = p.PulledAt.Add(-10 * time.Second)
	}
	return p
}
func (f *fakeLive) Begin(ctx context.Context, after uint64) (*evidencereader.Sample, error) {
	if f.identity != nil {
		f.epoch = uint64(f.barriers + 1)
	}
	p, err := f.synthetic.Begin(ctx, after)
	return f.frame(p), err
}
func (f *fakeLive) Latest(ctx context.Context, after uint64) (*evidencereader.Sample, error) {
	f.latestCalls++
	p, err := f.synthetic.Latest(ctx, after)
	f.frame(p)
	if f.nextPixels != nil {
		p.Pixels = f.nextPixels
		p.SHA256 = fmt.Sprintf("%x", sha256.Sum256(p.Pixels))
	}
	return p, err
}
func (f *fakeLive) Refresh(ctx context.Context, after uint64) (*evidencereader.Sample, error) {
	if f.guardChange {
		f.nextPixels = append([]byte(nil), f.pixels...)
		for y := 245; y < 255; y++ {
			i := 4 * (y*1000 + 495)
			clear(f.nextPixels[i : i+10*4])
		}
		f.guardChange = false
	}
	p, err := f.Latest(ctx, after)
	f.nextPixels = nil
	if f.revoke {
		f.revoke = false
		close(f.invalid)
		f.invalid = nil
	}
	return p, err
}
func (f *fakeLive) Verify(_ context.Context, condition string, _ int) (qwen4.Result, error) {
	f.condition = condition
	p := f.frame(f.sample(f.seq))
	v := f.result(f.verdict, p)
	v.ProofPixels = f.pixels
	v.Verdict = f.verdict
	return v, nil
}

type fixtureHost struct {
	preflight, calls int
	failure          error
}

func (h *fixtureHost) Close() {}

func (h *fixtureHost) Preflight(context.Context, evidencepull.Header, Operation) error {
	h.preflight++
	return h.failure
}
func (h *fixtureHost) Dispatch(ctx context.Context, _ evidencepull.Header, c Call, accepted func(Submission) error) (Receipt, error) {
	h.calls++
	return successful(ctx, c, accepted)
}

func episodeFixture(t *testing.T, answers ...string) (*episode, *fakeLive, *fixtureHost) {
	t.Helper()
	e, model, host := liveEpisodeFixture(t, answers...)
	e.session.legacyInference = true
	return e, model, host
}

func liveEpisodeFixture(t *testing.T, answers ...string) (*episode, *fakeLive, *fixtureHost) {
	t.Helper()
	_, model := fixtureSession(t, answers...)
	pixels := make([]byte, 1000*500*4)
	for i := range pixels {
		pixels[i] = 255
	}
	pixels[0] = 33
	stream := &fakeLive{synthetic: model, pixels: pixels, digest: fmt.Sprintf("%x", sha256.Sum256(pixels))}
	c := fixtureConfig()
	j, err := NewJournal(filepath.Join(t.TempDir(), "run"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := j.Close(); err != nil {
			t.Error(err)
		}
	})
	s, err := NewSession(c.Task, stream)
	if err != nil {
		t.Fatal(err)
	}
	h := &fixtureHost{}
	return &episode{config: c, session: s, stream: stream, host: h, log: j, result: &Assessment{}}, stream, h
}

func TestEpisodeLifecycleAndPrivateEvidence(t *testing.T) {
	e, f, h := episodeFixture(t, "CLICK label", "500,500", "WAIT", "RIGHT new", "501,501", "DONE")
	if err := e.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := e.result
	if a.End != "model_done" || a.Inputs != 2 || a.Receipts != 2 || a.Waits != 1 || a.Decisions != 4 || a.Proof == nil || a.Proof.Verdict != "YES" || a.Accepted || h.calls != 2 || f.barriers != 3 {
		t.Fatalf("incorrect lifecycle %+v", a)
	}
	dir := e.log.root
	file, err := os.Open(filepath.Join(dir, "proof.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	img, err := png.Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	r, _, b, _ := img.At(0, 499).RGBA()
	if b>>8 != 33 || r>>8 != 255 {
		t.Fatal("incorrect proof orientation or channel order")
	}
	rows, err := os.Open(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	scanner := bufio.NewScanner(rows)
	var calls []string
	for scanner.Scan() {
		var row struct{ Event string }
		if err := json.Unmarshal(scanner.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(row.Event, "input.") || row.Event == "submission" || row.Event == "receipt" {
			calls = append(calls, row.Event)
		}
	}
	if scanner.Err() != nil || strings.Join(calls, ",") != "input.prepared,input.sending,submission,receipt,input.prepared,input.sending,submission,receipt" {
		t.Fatal("unsafe send order", calls)
	}
}

func TestEpisodeBudgetsVetoAndReplan(t *testing.T) {
	for _, mode := range []string{"expired", "repeat", "veto", "turn", "action", "superseded", "preflight", "handoff", "verdict"} {
		t.Run(mode, func(t *testing.T) {
			e, f, h := episodeFixture(t, "CLICK target", "500,500", "CLICK target", "500,500")
			var want error
			calls := 0
			switch mode {
			case "expired":
				f.expired = true
				calls = 2
				f.answers = append(f.answers, "HANDOFF")
			case "repeat":
				f.answers = append(f.answers, "HANDOFF")
				calls = 2
			case "veto":
				e.config.Scope.Operations = []Operation{Right}
				f.answers = append(f.answers, "HANDOFF")
			case "turn":
				e.config.Limits.Decisions = 1
				calls = 1
			case "action":
				e.config.Limits.Actions = 0
				f.answers = []string{"CLICK target", "DONE"}
			case "superseded":
				calls = 0
				f.revoke = true
				f.answers = []string{"CLICK target", "500,500", "HANDOFF"}
			case "preflight":
				h.failure = ErrCursor
				f.answers = []string{"CLICK target", "500,500", "HANDOFF"}
			case "handoff":
				f.answers = []string{"HANDOFF"}
			case "verdict":
				f.answers = []string{"DONE"}
				f.verdict = "NO"
				e.config.Limits.Decisions = 1
			}
			if err := e.run(context.Background()); !errors.Is(err, want) || h.calls != calls || e.result.Accepted {
				t.Fatalf("got %v, calls %d, %+v", err, h.calls, e.result)
			}
			if mode == "superseded" && (e.result.Discarded != 1 || e.result.Decisions != 2 || e.result.End != "handoff") {
				t.Fatal("did not replan")
			}
			if mode == "preflight" && (e.result.Vetoes != 1 || e.result.End != "handoff") {
				t.Fatal(e.result)
			}
			if mode == "verdict" && e.result.Proof.Verdict != "NO" {
				t.Fatal("overrode negative proof")
			}
		})
	}
}

func TestJournalStorageAndStop(t *testing.T) {
	dir := t.TempDir()
	if _, err := NewJournal(dir); err != ErrJournal {
		t.Fatal("overwrote directory")
	}
	if _, err := NewJournal("relative"); err != ErrJournal {
		t.Fatal("accepted relative directory")
	}
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := NewJournal(filepath.Join(dir, "scratch")); err != ErrJournal {
		t.Fatal("wrote inside checkout")
	}
	e, _, h := episodeFixture(t, "CLICK target", "500,500")
	ctx, stop := e.log.Watch(context.Background())
	defer stop()
	if err := os.WriteFile(filepath.Join(e.log.root, "STOP"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("watch missed STOP")
	}
	if err := e.run(ctx); !errors.Is(err, context.Canceled) || h.calls != 0 {
		t.Fatal("ignored STOP", err)
	}
}

// A changing background cannot consume a read or suppress the model's choice.
func TestEpisodeAnimatedBackground(t *testing.T) {
	for _, keyboard := range []bool{false, true} {
		e, f, h := episodeFixture(t, "CLICK label", "500,500", "DONE")
		if keyboard {
			e.config = keysConfig()
			f.answers = []string{"PRESS Key_9", "DONE"}
		}
		e.config.Limits.Decisions = 2
		e.config.Scope.Motion = &Rect{0, 460, 1000, 500}
		f.nextPixels = append([]byte(nil), f.pixels...)
		clear(f.nextPixels[:1000*40*4])
		if err := e.run(context.Background()); err != nil || h.calls != 1 || e.result.Decisions != 2 || e.result.Discarded != 0 || e.result.End != "model_done" {
			t.Fatalf("keyboard=%v err=%v result=%+v", keyboard, err, e.result)
		}
		data, err := os.ReadFile(filepath.Join(e.log.root, "events.jsonl"))
		if err != nil || strings.Count(string(data), `"digestChanged":true,"global":true,"tile":true`) != 2 {
			t.Fatal("missing guard or dispatch diagnostics", err)
		}
	}
}

func TestDiscardBeforeDecisionDoesNotSpendBudget(t *testing.T) {
	e, f, h := episodeFixture(t, "WAIT", "HANDOFF")
	e.config.Limits.Decisions = 1
	f.corrupt = func(r *qwen4.Result) {
		f.corrupt = nil
		close(f.invalid)
		f.invalid = nil
		f.epoch++
	}
	if err := e.run(context.Background()); err != nil || h.calls != 0 || e.result.Decisions != 1 || e.result.Discarded != 1 || e.result.End != "handoff" {
		t.Fatalf("err=%v result=%+v", err, e.result)
	}
}

func TestEpisodeRecoversAfterUnsentProposals(t *testing.T) {
	// Each new model decision may repeat a delivered input.
	e, f, h := episodeFixture(t,
		"CLICK first", "500,500",
		"CLICK first", "508,508",
		"CLICK outside", "0,0",
		"CLICK first", "500,500",
		"CLICK outside", "999,999",
		"CLICK next", "700,500",
		"DONE")
	e.config.Limits.Actions = 4
	if err := e.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := e.result
	if a.End != "model_done" || a.Proof == nil || a.Proof.Verdict != "YES" ||
		a.Decisions != 7 || a.Inputs != 4 || a.Receipts != 4 || a.Vetoes != 2 ||
		h.calls != 4 || h.preflight != 4 || f.barriers != 6 {
		t.Fatalf("unexpected recovery %+v", a)
	}
	if !strings.Contains(f.prompts[6], "outside authorization") {
		t.Fatal("missing reason for unsent proposal")
	}
	data, err := os.ReadFile(filepath.Join(e.log.root, "events.jsonl"))
	if err != nil || strings.Count(string(data), ErrVeto.Error()) != 2 {
		t.Fatalf("expected region veto twice: %v", err)
	}
}

func TestObservationDoesNotRequireWindowsInputIdentity(t *testing.T) {
	e, f, h := episodeFixture(t, "HANDOFF")
	f.identity = func(p *evidencereader.Sample) { p.ForegroundPath = "not a Windows path" }
	if err := e.run(context.Background()); err != nil || len(f.prompts) != 1 || h.calls != 0 {
		t.Fatal(err, e.result)
	}
}

func TestNoDecisionQuota(t *testing.T) {
	e, _, _ := episodeFixture(t, "WAIT", "DONE")
	e.config.Limits.Decisions = 0
	if err := e.run(context.Background()); err != nil || e.result.End != "model_done" {
		t.Fatal(err, e.result)
	}
}

func TestRepeatedVetoCannotExtendDecisionBudget(t *testing.T) {
	e, f, h := episodeFixture(t, "CLICK blocked", "0,0", "CLICK blocked", "0,0", "CLICK blocked", "0,0", "WAIT")
	e.config.Limits.Decisions = 4
	if err := e.run(context.Background()); err != nil || e.result.End != "decision_budget" ||
		e.result.Vetoes != 3 || e.result.Decisions != 4 || f.barriers != 4 || h.preflight != 0 || h.calls != 0 {
		t.Fatalf("unexpected budget outcome %+v %v", e.result, err)
	}
}

func TestPromptAdvertisesOnlyRemainingOperations(t *testing.T) {
	for _, mode := range []string{"read-only", "last decision", "after input"} {
		t.Run(mode, func(t *testing.T) {
			e, f, _ := episodeFixture(t, "HANDOFF")
			e.config.Scope.Operations = []Operation{Click}
			switch mode {
			case "read-only":
				e.config.Limits.Actions = 0
				e.config.Scope.Operations = nil
			case "last decision":
				e.config.Limits.Decisions = 1
			case "after input":
				e.config.Limits.Actions = 1
				f.answers = []string{"CLICK target", "500,500", "HANDOFF"}
			}
			if err := e.run(context.Background()); err != nil {
				t.Fatal(err)
			}
			if mode == "after input" && (!strings.Contains(f.prompts[0], "CLICK") || strings.Contains(f.prompts[0], "RIGHT")) {
				t.Fatal(f.prompts[0])
			}
			p := strings.Split(f.prompts[len(f.prompts)-1], "Goal:")[0]
			if strings.Contains(p, "CLICK") != (mode == "last decision") || strings.Contains(p, "RIGHT") || !strings.Contains(p, "DONE") {
				t.Fatal(p)
			}
		})
	}
}

type contextFullLive struct{ *fakeLive }

func (f *contextFullLive) Ask(_ context.Context, _ string, limit int) (qwen4.Result, error) {
	if limit != 1500 {
		return qwen4.Result{}, fmt.Errorf("unexpected limit %d", limit)
	}
	return qwen4.Result{Answer: &qwen4.Answer{Metrics: qwen4.Metrics{Tokens: limit, Finish: "length"}}}, qwen4.ErrLimit
}

func TestOutputLimitStopsWithoutRetry(t *testing.T) {
	e, f, h := episodeFixture(t)
	e.session.stream = &contextFullLive{f}
	if err := e.run(context.Background()); !errors.Is(err, qwen4.ErrLimit) || h.calls != 0 || e.result.TokenBudget != (BudgetCounts{Requests: 1, Truncations: 1}) {
		t.Fatal(err, e.result)
	}
}

func TestRejectedAnswerReplansOnNewFrame(t *testing.T) {
	e, f, h := episodeFixture(t, "not an action", "DONE")
	if err := e.run(context.Background()); err != nil || h.calls != 0 || f.barriers != 1 || e.result.Discarded != 1 {
		t.Fatal(err, e.result)
	}
}

func TestNoExtraFrameWaitBeforePreflight(t *testing.T) {
	e, f, h := episodeFixture(t, "CLICK button", "500,500", "DONE")
	if err := e.run(context.Background()); err != nil || h.calls != 1 || f.latestCalls != 1 {
		t.Fatal(err, f.latestCalls)
	}
}

func TestAdjacentDifferentControls(t *testing.T) {
	e, _, h := episodeFixture(t, "CLICK first", "500,500", "CLICK second", "508,508", "DONE")
	if err := e.run(context.Background()); err != nil || h.calls != 2 || e.result.Vetoes != 0 {
		t.Fatal(err, e.result)
	}
}

func TestPostDecisionPixelsDoNotOverrideModel(t *testing.T) {
	for _, replies := range [][]string{
		{"CLICK label", "500,500"}, {"DRAG left | center", "100,100", "500,500"},
		{"DRAG center | left", "500,500", "100,100"}, {"MOVE label", "500,500"}, {"PRESS Key_9"},
	} {
		t.Run(replies[0], func(t *testing.T) {
			answers := append([]string{"READY", "label visible"}, replies...)
			e, f, h := liveEpisodeFixture(t, append(answers, "READY", "updated", "HANDOFF")...)
			e.config.Scope = DesktopScope()
			f.guardChange = true
			if err := e.run(context.Background()); err != nil || h.calls != 1 || e.result.Discarded != 0 || e.result.Receipts != 1 || e.result.End != "handoff" {
				t.Fatal(err, e.result)
			}
		})
	}
}

func TestRevokedForegroundStillCancelsDispatch(t *testing.T) {
	e, f, h := liveEpisodeFixture(t, "READY", "ready", "CLICK label", "500,500", "READY", "changed", "HANDOFF")
	f.revoke = true
	if err := e.run(context.Background()); err != nil || h.calls != 0 || e.result.Discarded != 1 || e.result.End != "handoff" {
		t.Fatal(err, e.result)
	}
}

func TestProofDistinguishesMissingEvidenceFromContradiction(t *testing.T) {
	for verdict, end := range map[string]string{"UNKNOWN": "proof_unknown", "NO": "proof_contradicted", "YES": "model_done"} {
		e, f, h := episodeFixture(t, "DONE")
		f.verdict = verdict
		e.config.Limits.Decisions = 1
		if err := e.run(context.Background()); err != nil || e.result.End != end || h.calls != 0 {
			t.Fatal(err, e.result)
		}
	}
}

type malformedProof struct{ *fakeLive }

func (m malformedProof) Verify(context.Context, string, int) (qwen4.Result, error) {
	return qwen4.Result{}, qwen4.ErrVerdict
}
func TestBadProofReplyReobservesWithoutAccepting(t *testing.T) {
	e, f, h := episodeFixture(t, "DONE", "HANDOFF")
	e.session.stream = malformedProof{f}
	if err := e.run(context.Background()); err != nil || h.calls != 0 || e.result.End != "handoff" || e.result.Proof != nil || e.result.Discarded != 1 {
		t.Fatal(err, e.result)
	}
}

func TestProofFeedbackResumesModel(t *testing.T) {
	for _, v := range []string{"NO", "UNKNOWN"} {
		e, f, h := episodeFixture(t, "DONE", "CLICK fix", "500,500", "HANDOFF")
		f.verdict = v
		if err := e.run(context.Background()); err != nil || h.calls != 1 || e.result.End != "handoff" || !strings.Contains(f.prompts[1], "Visual verification: "+v) {
			t.Fatal(err, e.result)
		}
	}
}

// A complete round trip can begin and end on identical pixels. The
// synthetic answers exercise the loop, not the quality of model inference.
func TestSingleEpisodeRelaunchWithSameInitialAndFinalScreen(t *testing.T) {
	e, f, h := episodeFixture(t, "CLICK exit", "500,500", "CHORD Key_LeftAlt Key_Tab", "CLICK launcher window", "500,500", "CLICK launch", "500,500", "PRESS Key_Enter", "WAIT", "DONE")
	e.config.Scope.Operations = append(e.config.Scope.Operations, Press, Chord)
	e.config.Scope.Keyboard = &KeyboardScope{Keys: []string{"Key_Enter"}, Chords: [][]string{{"Key_LeftAlt", "Key_Tab"}}}
	e.config.Task = Task{Goal: "Relaunch", Guide: "Read screen.\nExit, launch and sign in.", Condition: "Home visible."}
	e.config.Limits.Actions = 5
	e.session.task = e.config.Task
	if err := e.config.Validate(); err != nil {
		t.Fatal(err)
	}
	f.identity = func(p *evidencereader.Sample) {
		switch f.barriers {
		case 0:
		case 1, 2, 3:
			name := []string{"", "Unexpected.exe", "Shell.exe", "Launcher.exe"}[f.barriers]
			p.ForegroundExecutable, p.ForegroundPath, p.Source.PID = name, "C:\\"+name, uint32(88+f.barriers)
		default:
			p.Source.PID = 101
			p.Source.Epoch = 5
		}

	}
	if err := e.run(context.Background()); err != nil || e.result.End != "model_done" || e.result.Receipts != 5 || h.calls != 5 || e.result.Decisions != 7 || e.result.Proof.Verdict != "YES" {
		t.Fatal(err, e.result)
	}
	policy := f.prompts[len(f.prompts)-1]
	for _, want := range []string{`"target":"exit"`, "Key_Tab", `"target":"launcher window"`, `"target":"launch"`, "Key_Enter", "Relaunch"} {
		if !strings.Contains(policy, want) {
			t.Fatal(policy)
		}
	}
	if f.condition != e.config.Task.Condition {
		t.Fatal(f.condition)
	}
}

func TestLiveMaxTokens(t *testing.T) {
	e, f, _ := liveEpisodeFixture(t, "READY", "ready", "CLICK label", "500,500", "READY", "updated", "DONE")
	if err := e.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.limits) != 7 || f.limits[0] != 1500 || f.limits[1] != 1500 || f.limits[2] != 1500 {
		t.Fatal(f.limits)
	}
}

func TestModelExitNeedsNoFollowUpFrame(t *testing.T) {
	for reply, end := range map[string]string{"HANDOFF panel obscured": "handoff", "DONE": "model_done"} {
		e, f, h := liveEpisodeFixture(t, "READY", "screen", reply)
		f.revoke = true // A redundant Refresh would revoke the binding.
		if err := e.run(context.Background()); err != nil || e.result.End != end || f.latestCalls != 3 || e.result.Decisions != 1 || h.calls != 0 || e.result.Proof != nil {
			t.Fatal(reply, err, e.result)
		}
	}
}

func TestLiveStagedDecisions(t *testing.T) {
	for _, tc := range []struct {
		replies []string
		inputs  int
	}{
		{[]string{"CLICK label", "500,500"}, 1},
		{[]string{"DRAG tile | slot", "300,500", "600,500"}, 1},
		{[]string{"RIGHT item", "1000,500"}, 0},
		{[]string{"DRAG tile | slot", "0,0", "bad"}, 0},
		{[]string{"CLICK AT 500,500"}, 0},
		{[]string{"MOVE [500,500]"}, 0},
		{[]string{"DRAG tile | AT 600,500"}, 0},
		{[]string{"PRESS Key_9"}, 1},
		{[]string{`TEXT "redacted"`}, 1},
	} {
		answers := append([]string{"READY", "ready"}, tc.replies...)
		e, m, h := liveEpisodeFixture(t, append(answers, "READY", "updated", "DONE")...)
		e.config.Scope = DesktopScope()
		if err := e.run(context.Background()); err != nil || h.calls != tc.inputs || h.preflight != tc.inputs ||
			e.result.Receipts != tc.inputs || e.result.Discarded != 1-tc.inputs || m.barriers != 1 ||
			e.result.ByStage[Stability].Requests != 2 || e.result.ByStage[Observe].Requests != 2 || e.result.ByStage[Decide].Requests != 2 ||
			e.result.ByStage[Locate].Requests != len(tc.replies)-1 || len(m.prompts) != 5+len(tc.replies) ||
			m.condition != "" || e.result.End != "model_done" || e.result.Accepted || e.result.Proof != nil || !e.session.terminal {
			t.Fatal(tc.replies, err, e.result)
		}
		if !strings.Contains(m.prompts[2], e.config.Task.Condition) || !strings.Contains(m.prompts[2], "DRAG <source> | <destination>") ||
			strings.Contains(m.prompts[len(m.prompts)-1], "redacted") {
			t.Fatal(m.prompts)
		}
	}
}

func TestFeedbackReportsFactsOnly(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		location := "unknown"
		if revoke {
			location = "500,500"
		}
		e, f, h := liveEpisodeFixture(t, "READY", "ready", "CLICK label", location, "READY", "changed", "HANDOFF")
		f.revoke = revoke
		if err := e.run(context.Background()); err != nil || len(f.prompts) != 7 || h.calls != 0 {
			t.Fatal(err, e.result)
		}
		_, tail, ok := strings.Cut(f.prompts[6], "Last attempt: ")
		line, _, _ := strings.Cut(tail, "\n")
		if !ok || !strings.HasSuffix(line, "not sent.") && !strings.HasSuffix(line, "No input was sent.") {
			t.Fatal(line)
		}
	}
}

func TestPromptMatchesToolsWithoutStrategy(t *testing.T) {
	for _, scope := range []Scope{{}, DesktopScope()} {
		s := Session{task: fixtureTask, scope: scope}
		prompt, err := s.decisionPrompt("")
		if err != nil || !strings.Contains(prompt, "Completion condition for DONE: "+fixtureTask.Condition+"\nEarlier turns") || strings.Contains(prompt, "tooltip") {
			t.Fatal(prompt, err)
		}
		for _, term := range []string{"CLICK <target>", "No coordinates.", "1-30000 ms", "256 Unicode", "CHORD keys (2-8)"} {
			if strings.Contains(prompt, term) != scope.Desktop {
				t.Fatal(term, prompt)
			}
		}
	}
}

func TestUnsentCommandsHaveAccurateHistory(t *testing.T) {
	for _, readonly := range []bool{true, false} {
		e, f, h := liveEpisodeFixture(t, "READY", "read", "PRESS Key_A", "READY", "read again", "HANDOFF")
		want := "outside authorization"
		if readonly {
			e.config.Limits.Actions = 0
			want = "observe only"
		}
		if err := e.run(context.Background()); err != nil || h.calls != 0 || len(f.prompts) != 6 || !strings.Contains(f.prompts[5], want) || !strings.Contains(f.prompts[5], "Key_A") || e.result.Vetoes != 1 {
			t.Fatal(err, e.result, f.prompts)
		}
	}
}

type interruptedAsk struct{ *fakeLive }

func (m interruptedAsk) AskStability(ctx context.Context, _ qwen4.StabilityWindow, prompt string, limit int) (qwen4.Result, error) {
	if len(m.prompts) == 4 {
		m.prompts = append(m.prompts, prompt)
		return qwen4.Result{}, qwen4.ErrChanged
	}
	return m.fakeLive.Ask(ctx, prompt, limit)
}

func TestBindingRetryPreservesActualFeedback(t *testing.T) {
	e, f, h := liveEpisodeFixture(t, "READY", "screen", "CLICK label", "unknown", "READY", "screen", "HANDOFF")
	e.stream = interruptedAsk{f}
	e.session.stream = e.stream
	if err := e.run(context.Background()); err != nil || h.calls != 0 || len(f.prompts) != 8 || f.prompts[4] != f.prompts[5] || !strings.Contains(f.prompts[7], "locate returned REALTIME_INVALID_POINT. No input was sent.") {
		t.Fatal(err, f.prompts)
	}
}

func TestJournalAliasStopAndPersistence(t *testing.T) {
	alias := filepath.Join(t.TempDir(), "run")
	j, err := NewJournal(alias)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := j.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err = os.WriteFile(filepath.Join(alias, "STOP"), nil, 0600); err != nil || j.checkStop() != context.Canceled {
		t.Fatal("STOP via output link", err)
	}
	if err = os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(j.root, "events.jsonl")); err != nil {
		t.Fatal(err)
	}
	if err = j.Record("fixture", true); err != nil {
		t.Fatal(err)
	}
}

// A short-lived caller can finish and remove its entire working directory
// before either viewer or lookup starts. Exercise the on-disk evidence path.
func TestOfflineJournalReplay(t *testing.T) {
	var root, alias string
	t.Run("fixture", func(t *testing.T) {
		alias = filepath.Join(t.TempDir(), "offline-replay")
		j, err := NewJournal(alias)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := j.Close(); err != nil {
				t.Error(err)
			}
		}()
		root = j.root
		guide := "Synthetic persistence fixture"
		if err = j.document("manifest.json", map[string]any{
			"protocol": Protocol, "start": j.start.UTC(), "runId": "fixture-offline", "journalId": j.ID(),
			"configuration": map[string]any{"task": Task{Goal: "Offline replay fixture", Guide: guide}},
			"guideSha256":   fmt.Sprintf("%x", sha256.Sum256([]byte(guide))),
		}); err != nil {
			t.Fatal(err)
		}
		pixels := []byte{0, 128, 255, 0}
		var header evidencepull.Header
		header.Width, header.Height, header.Sequence = 1, 1, 1
		header.SHA256, header.Pixels = fmt.Sprintf("%x", sha256.Sum256(pixels)), pixels
		if err = j.picture(header, false); err != nil {
			t.Fatal(err)
		}
		frame := FrameRef{Sequence: header.Sequence, Digest: header.SHA256}
		id := "fixture-1"
		record := func(event string, data any) {
			t.Helper()
			if err := j.Record(event, data); err != nil {
				t.Fatal(err)
			}
		}
		record("inference.start", map[string]any{"id": id, "stage": Decide, "frame": frame, "prompt": "fixture"})
		record("inference.input", map[string]any{"id": id, "stage": Decide, "index": 0, "input": qwen4.ModelInput{Text: "<|im_start|>fixture", IDs: []int{248045, 1}, ImageKeys: []string{"1"}}})
		record("turn", map[string]any{"turn": map[string]any{"id": id, "frame": frame, "op": "CLICK",
			"tokenBudgets": []TokenBudget{{Stage: Decide, Prompt: "fixture"}},
			"branches":     []Inference{{Stage: Decide, Frame: frame, Answer: qwen4.Answer{Text: "CLICK fixture"}}}},
			"source": header})
		record("receipt", map[string]any{"call": map[string]string{"callId": id}, "invocationId": "fixture-only", "state": "COMPLETED"})
		if err = j.document("assessment.json", map[string]string{"end": "fixture"}); err != nil {
			t.Fatal(err)
		}
	})
	if _, err := os.Lstat(alias); !os.IsNotExist(err) {
		t.Fatal("caller path still present")
	}
	for _, name := range []string{"journal.json", "manifest.json", "events.jsonl", "assessment.json"} {
		if info, err := os.Stat(filepath.Join(root, name)); err != nil || info.Size() == 0 {
			t.Fatal(name, err)
		}
	}
	images, err := os.ReadDir(filepath.Join(root, "pixels"))
	if err != nil || len(images) != 1 {
		t.Fatal("missing PNG", err)
	}
}
