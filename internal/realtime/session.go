package realtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/locator"
	"github.com/qoli/WindowsAgent/internal/qwen4"
)

// Each turn runs on an immutable sample. The producer keeps replacing
// the latest slot while the model reads, decides and locates.
type Stream interface {
	Begin(context.Context, uint64) (*evidencereader.Sample, error)
	Snapshot() (*evidencereader.Sample, <-chan struct{}, error)
	Latest(context.Context, uint64) (*evidencereader.Sample, error)
	Ask(context.Context, string, int) (qwen4.Result, error)
	AskStability(context.Context, qwen4.StabilityWindow, string, int) (qwen4.Result, error)
	AskDecision(context.Context, qwen4.DecisionPrompt, int) (qwen4.Result, error)
	Barrier() error
}

var _ Stream = (*qwen4.Stream)(nil)

type FrameRef struct {
	Run      string `json:"runId"`
	Reader   string `json:"readerId"`
	Sequence uint64 `json:"sequence"`
	Epoch    uint64 `json:"epoch"`
	Digest   string `json:"sha256"`
}

func reference(h evidencepull.Header) FrameRef {
	return FrameRef{h.RunID, h.ReaderID, h.Sequence, h.Source.Epoch, h.SHA256}
}

type Stage string

const (
	Stability Stage = "stability"
	Observe   Stage = "observe"
	Decide    Stage = "decide"
	Act       Stage = "act"
	Locate    Stage = "locate"
)

func (stage Stage) isDecision() bool { return stage == Decide || stage == Act }

type Inference struct {
	Frame       FrameRef     `json:"frame"`
	Stage       Stage        `json:"stage"`
	Answer      qwen4.Answer `json:"answer"`
	ElapsedMS   float64      `json:"elapsedMs"`
	VisionMS    float64      `json:"visionMs"`
	ReusedImage uint64       `json:"reusedImageSequence,omitempty"`
}

type Proposal struct {
	ID    string   `json:"id"`
	Frame FrameRef `json:"frame"`
	Decision
	Point Point `json:"point"`
	To    Point `json:"to"`
}

func (p Proposal) trace(reason string) any {
	return struct {
		Proposal
		Point  *Point `json:"point,omitempty"`
		To     *Point `json:"to,omitempty"`
		Reason string `json:"reason"`
	}{p, p.Op.point(p.Point), p.Op.destination(p.To), reason}
}

const MaxTokens = 1500

// TokenBudget records the request even when no valid answer was returned.
// Keep the event name for Inspector compatibility.
type TokenBudget struct {
	RejectedResponse string  `json:"rejectedResponse,omitempty"`
	ResponseRedacted bool    `json:"responseRedacted,omitempty"`
	MaxTokens        int     `json:"maxTokens"`
	Prompt           string  `json:"prompt,omitempty"`
	Partial          string  `json:"partial,omitempty"`
	Failure          string  `json:"error,omitempty"`
	Stage            Stage   `json:"stage"`
	Truncated        bool    `json:"truncated"`
	Generated        *int    `json:"generatedTokens,omitempty"`
	ElapsedMS        float64 `json:"elapsedMs"`
}

type Turn struct {
	Locations       []Localization `json:"locations,omitempty"`
	StabilityFrames []FrameRef     `json:"stabilityFrames,omitempty"`
	Budgets         []TokenBudget  `json:"tokenBudgets,omitempty"`
	Proposal
	Reading  string                 `json:"reading"`
	Branches []Inference            `json:"branches"`
	Sample   *evidencereader.Sample `json:"-"`
}

// A keyboard turn has no location. Keep (0,0) for a real corner click.
func (t Turn) MarshalJSON() ([]byte, error) {
	type plain Turn
	return json.Marshal(struct {
		plain
		Point *Point `json:"point,omitempty"`
		To    *Point `json:"to,omitempty"`
	}{plain(t), t.Op.point(t.Point), t.Op.destination(t.To)})
}

// A boundary may veto further work, never supply a model answer. The
// proposal is passed by value, and the sample is immutable.
type Boundary func(context.Context, Stage, *evidencereader.Sample, Proposal) error

// One owner advances the session. Input execution is asynchronous and
// there is no queue of decisions or tool requests.
type Session struct {
	mode                    Mode
	locators                locator.Tools
	detector                Detector
	tools                   map[Stage]qwen4.Identity
	maxTokens               int
	feedback                string
	journal                 *Journal
	task                    Task
	scope                   Scope
	dragDurationMS          uint32
	observeOnly             bool // prompt only; the dispatch boundary enforces budgets
	stream                  Stream
	nonce                   string
	turns                   uint64
	previous                FrameRef
	frameWidth, frameHeight int

	// A dispatch guard advances previous but has no language checkpoint.
	lastFullFrame FrameRef
	history       []memory
	priorInputs   []string
	invocations   map[string]bool
	pending       *Turn
	flight        *flight
	terminal      bool
}

func (s *Session) outputLimit(stage Stage) int {
	if n := s.tools[stage].MaxOutputTokens; n > 0 {
		return n
	}
	if s.maxTokens > 0 {
		return s.maxTokens
	}
	return MaxTokens
}

func NewSession(task Task, stream Stream) (*Session, error) {
	return NewSessionWithScope(task, stream, Scope{})
}

// NewSessionWithScope gives standalone stream replays the same command
// vocabulary as an episode. The caller still owns budgets and dispatch.
func NewSessionWithScope(task Task, stream Stream, scope Scope) (*Session, error) {
	if err := task.validate(); err != nil || stream == nil {
		return nil, ErrTask
	}
	if err := scope.validate(); err != nil {
		return nil, err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	return &Session{task: task, stream: stream, scope: fixedScope(scope),
		nonce: hex.EncodeToString(id[:]), invocations: make(map[string]bool)}, nil
}

func (s *Session) pin(p *evidencereader.Sample) error {
	if p == nil || p.Kind != "frame" || p.Source == nil || p.Invalid == nil || p.Width <= 0 || p.Height <= 0 || p.RunID == "" || p.ReaderID == "" || p.Source.Epoch == 0 || p.SHA256 == "" {
		return ErrFrame
	}
	now, prev := reference(p.Header), s.previous
	if now.Sequence <= prev.Sequence || prev.Sequence != 0 && (now.Run != prev.Run || now.Reader != prev.Reader || now.Epoch < prev.Epoch) {
		return ErrFrame
	}
	if now.Epoch != prev.Epoch {
		s.lastFullFrame = FrameRef{}
	}
	s.previous = now
	s.frameWidth, s.frameHeight = p.Width, p.Height
	return nil
}

var literalTextCommand = regexp.MustCompile(`(?i)\bTEXT\b`)

// Only parser and locator feedback belongs in the next prompt. Operational
// errors remain in the journal, even when the turn can be discarded.
func invalidAnswer(err error) bool {
	var miss locator.Miss
	return errors.As(err, &miss) || err == locator.ErrDisabled || err == locator.ErrRequest || err == qwen4.ErrOutput || err == ErrOutput || err == ErrPoint
}

// Next asks Stability about four fresh captures. WAIT ends the turn immediately.
// READY pins the newest capture for all remaining stages.
func (s *Session) Next(ctx context.Context, check Boundary) (t Turn, err error) {
	if s.terminal {
		return t, ErrClosed
	}
	if s.pending != nil {
		return t, ErrPending
	}
	if check == nil {
		return t, ErrTask
	}
	decisionStage := s.mode.DecisionStage()
	jsonDecision := decisionStage == Act || s.task.ObservePrompt != ""
	var rawDecision string
	defer func() {
		// Preserve rejected output only for the journal, never as a parsed action.
		if n := len(t.Budgets); s.journal != nil && err == ErrOutput && n > 0 && n == len(t.Branches) {
			b := &t.Budgets[n-1]
			if b.Stage.isDecision() && t.Branches[n-1].Answer.Text == "" {
				if jsonDecision || literalTextCommand.MatchString(rawDecision) {
					b.ResponseRedacted = true
				} else {
					b.RejectedResponse = rawDecision
				}
			}
		}
		// Assigning an ID starts a turn on a complete Stability window.
		// Any error inside that turn leaves the session available for the
		// next one. Acquisition, cancellation and journal failures belong
		// to the enclosing session.
		if err != nil && (ctx.Err() != nil || errors.Is(err, ErrJournal) ||
			(t.ID == "" && !errors.Is(err, ErrSuperseded) && !errors.Is(err, qwen4.ErrChanged))) {
			s.terminal = true
		}
	}()
	after := s.previous.Sequence
	var frames qwen4.StabilityWindow
	after, err = s.startWindow(ctx, &frames, after)
	if err != nil {
		return t, err
	}
	p, err := s.stream.Begin(ctx, after)
	if err != nil {
		return t, err
	}
	if err = s.pin(p); err != nil {
		return t, err
	}
	latest, _, err := s.stream.Snapshot()
	if err != nil {
		return t, err
	}
	if latest != nil && latest.Sequence > p.Sequence {
		next, err := s.stream.Begin(ctx, p.Sequence)
		if err != nil {
			return t, err
		}
		if next == nil {
			return t, ErrFrame
		}
		if next.Invalid != p.Invalid {
			return t, ErrSuperseded
		}
		if err = s.pin(next); err != nil {
			return t, err
		}
		copy(frames[:], frames[1:])
		frames[len(frames)-2] = p
		p = next
	}
	prev := frames[len(frames)-2]
	if err = compareBinding(prev, p); err != nil {
		return t, err
	}
	if p.Sequence <= prev.Sequence {
		return t, ErrFrame
	}
	frames[len(frames)-1] = p
	for _, frame := range frames {
		t.StabilityFrames = append(t.StabilityFrames, reference(frame.Header))
	}
	s.turns++
	t.Sample = p
	t.Frame = s.previous
	t.ID = fmt.Sprintf("%s-%d", s.nonce, s.turns)
	var handle string
	infer := func(stage Stage, prompt string, decision *qwen4.DecisionPrompt) (string, error) {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		cold := handle == ""
		limit := s.outputLimit(stage)

		if s.journal != nil {
			progress := map[string]any{"id": t.ID, "frame": t.Frame, "stage": stage, "prompt": prompt, "limit": limit, "thinkingTrace": false}
			if s.tools != nil {
				progress["runtime"] = s.tools[stage]
			}
			if stage == Stability {
				progress["stabilityFrames"] = t.StabilityFrames
			}
			if n := len(t.Branches); n == 0 || t.Branches[n-1].Frame != t.Frame {
				progress["source"] = p.Header
			}
			if n := len(t.Branches); n > 0 {
				// Preserve the validated summary for older readers.
				progress["previous"] = t.Branches[n-1]
			}
			if err := s.journal.appendEvent("inference.start", progress, false); err != nil {
				return "", err
			}
		}
		var journalErr error
		var decoded *qwen4.Answer
		var decodedMS float64
		ctx := ctx
		if s.journal != nil {
			ctx = qwen4.WithResponseTrace(ctx, func(answer qwen4.Answer, ms float64) {
				decoded, decodedMS = &answer, ms
			})
			ctx = qwen4.WithInputTrace(ctx, func(input qwen4.ModelInput) {
				journalErr = s.journal.appendEvent("inference.input", map[string]any{
					"id": t.ID, "stage": stage, "index": len(t.Budgets), "input": input,
				}, false)
			})
		}
		var res qwen4.Result
		var e error
		if stage == Stability {
			res, e = s.stream.AskStability(ctx, frames, prompt, limit)
		} else if decision != nil {
			res, e = s.stream.AskDecision(ctx, *decision, limit)
		} else {
			res, e = s.stream.Ask(ctx, prompt, limit)
		}
		if s.journal != nil {
			if decoded == nil {
				decoded, decodedMS = res.Answer, res.ElapsedMS
			}
			if err := s.journal.recordResponse(t.ID, stage, len(t.Budgets), decoded, decodedMS, e); err != nil {
				return "", err
			}
		}
		if journalErr != nil {
			return "", journalErr
		}
		// Keep PNG encoding out of the sample-to-inference interval.
		if s.journal != nil {
			if stage == Stability {
				for _, frame := range frames[:len(frames)-1] {
					if err := s.journal.picture(frame.Header); err != nil {
						return "", err
					}
				}
			}
			if err := s.journal.picture(p.Header); err != nil {
				return "", err
			}
		}
		budget := TokenBudget{MaxTokens: limit, Prompt: prompt, Stage: stage, Truncated: e == qwen4.ErrLimit, ElapsedMS: res.ElapsedMS}
		if e != nil {
			budget.Failure = e.Error()
		}
		if res.Answer != nil {
			// Unparsed decisions can contain literal TEXT payloads.
			if !stage.isDecision() && budget.Truncated {
				budget.Partial = res.Answer.Partial
			}
			n := res.Answer.Tokens
			budget.Generated = &n
		}
		t.Budgets = append(t.Budgets, budget)
		if e != nil {
			return "", e
		}
		f := res.Frame
		if res.ReusedImage != 0 {
			source := t.Frame
			source.Sequence = res.ReusedImage
			if !cold || source != s.lastFullFrame || source.Sequence >= t.Frame.Sequence || (stage != Stability && res.VisionMS != 0) {
				return "", ErrFrame
			}
		}
		if res.Code != "" || res.Fatal || f == nil || f.Handle == "" || f.Evidence == nil || f.Evidence.Source == nil ||
			reference(*f.Evidence) != t.Frame {
			return "", ErrFrame
		}
		if f.Digest != t.Frame.Digest || f.Width != p.Width || f.Height != p.Height || handle != "" && f.Handle != handle {
			return "", ErrFrame
		}
		handle = f.Handle
		a := res.Answer
		if a == nil || a.Finish != "stop" || a.Tokens < 1 || strings.TrimSpace(a.Text) == "" {
			return "", ErrOutput
		}
		if a.TextPin != 0 && (decision == nil || a.TextPin <= 0 || a.TextPin >= a.Prompt || a.Reused > a.TextPin) {
			return "", ErrFrame
		}
		if cold && a.Reused != 0 && a.TextPin == 0 && res.ReusedImage == 0 {
			return "", ErrFrame
		}
		s.lastFullFrame = t.Frame
		t.Branches = append(t.Branches, Inference{Frame: t.Frame, Stage: stage, Answer: *a, ElapsedMS: res.ElapsedMS, VisionMS: res.VisionMS, ReusedImage: res.ReusedImage})
		if stage.isDecision() {
			rawDecision = a.Text
			t.Branches[len(t.Branches)-1].Answer.Text = ""
		}
		return strings.TrimSpace(a.Text), ctx.Err()
	}
	ask := func(stage Stage, prompt string) (string, error) {
		if err := s.selectTool(stage); err != nil {
			return "", err
		}
		return infer(stage, prompt, nil)
	}
	decide := func() (string, error) {
		// Select the decision model before trimming with its tokenizer.
		if err := s.selectTool(decisionStage); err != nil {
			return "", err
		}
		prompt, err := s.buildDecisionPrompt(t.Reading, false)
		if err != nil {
			return "", err
		}
		return infer(decisionStage, prompt.String(), &prompt)
	}
	boundary := func(stage Stage) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := check(ctx, stage, p, t.Proposal); err != nil {
			return err
		}
		select {
		case <-p.Invalid:
			return qwen4.ErrChanged
		default:
			return ctx.Err()
		}
	}
	reply, e := ask(Stability, s.task.stabilityPrompt())
	frames = qwen4.StabilityWindow{}
	if e != nil {
		return t, e
	}
	switch reply {
	case "READY":
	case string(Wait):
		t.Op = Wait
	default:
		return t, ErrOutput
	}
	if err = boundary(Stability); err != nil {
		return t, err
	}
	if t.Op == Wait {
		copy := t
		s.pending = &copy
		return t, nil
	}
	if decisionStage != Act {
		t.Reading, err = ask(Observe, s.task.observePrompt())
		if err != nil {
			return t, err
		}
		if err = boundary(Observe); err != nil {
			return t, err
		}
	}
	answer, err := decide()
	if err != nil {
		return t, err
	}
	select {
	case <-p.Invalid:
		return t, qwen4.ErrChanged
	default:
	}
	if jsonDecision {
		t.Decision, err = parseJSONDecision(answer, false, s.locators)
	} else {
		t.Decision, err = parseDecision(answer)
	}
	if err != nil {
		return t, err
	}
	if t.Op == Text {
		t.Branches[len(t.Branches)-1].Answer.Text = t.summary()
	} else {
		t.Branches[len(t.Branches)-1].Answer.Text = answer
	}
	if err = boundary(decisionStage); err != nil {
		return t, err
	}
	endpoints, e := requests(s.locators, t.Decision)
	if e != nil {
		return t, e
	}
	for i, r := range endpoints {
		point, e := s.localize(ctx, &t, r, ask)
		if e != nil {
			return t, e
		}
		if i == 0 {
			t.Point = point
		} else {
			t.To = point
		}
		if err = boundary(Locate); err != nil {
			return t, err
		}
	}
	copy := t
	s.pending = &copy
	return t, nil
}

func (s *Session) expect(id string) error {
	if s.terminal {
		return ErrClosed
	}
	if s.pending == nil || s.pending.ID != id || s.flight != nil {
		return ErrPending
	}
	return nil
}

// Waiting through loading screens must not erase delivered actions.
func (s *Session) archive(entries []memory) {
	for _, m := range entries {
		if m.Receipt == acknowledged {
			action := m.summary()
			if m.Op == Drag {
				action = "DRAG " + m.Target + " | " + m.Destination
			} else if m.Target != "" {
				action += " " + m.Target
			}
			s.priorInputs = append(s.priorInputs, action)
		}
	}
}

func (s *Session) note(t Turn, status string) {
	d := t.Decision
	d.Text = ""
	m := memory{Decision: d, Observed: t.Reading, Receipt: status}
	s.history = append(s.history, m)
	s.feedback = ""
}
func (s *Session) remember(status string) error {
	s.note(*s.pending, status)
	s.pending = nil
	if err := s.stream.Barrier(); err != nil {
		s.terminal = true
		return err
	}
	return nil
}

// Discard superseded work without suggesting any input was attempted.
func (s *Session) Discard(id string) error {
	if err := s.expect(id); err != nil {
		return err
	}
	s.pending = nil
	return nil
}

func (s *Session) Veto(id string) error {
	return s.block(id, vetoed+": outside authorization.")
}

func (s *Session) block(id, feedback string) error {
	if err := s.expect(id); err != nil {
		return err
	}
	if !s.pending.Op.input() {
		return ErrPending
	}
	return s.remember(feedback)
}

func (s *Session) Wait(id string) error {
	if err := s.expect(id); err != nil {
		return err
	}
	if s.pending.Op != Wait {
		return ErrPending
	}
	return s.remember(waited)
}

func (s *Session) Handoff(id string) error {
	return s.finish(id, Handoff)
}

// Done records the model claim without an independent inference.
func (s *Session) Done(id string) error { return s.finish(id, Done) }

func (s *Session) finish(id string, op Operation) error {
	if err := s.expect(id); err != nil {
		return err
	}
	if s.pending.Op != op {
		return ErrPending
	}
	s.terminal = true
	s.pending = nil
	return nil
}
