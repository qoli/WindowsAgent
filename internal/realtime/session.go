package realtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/qwen4"
)

// Decisions always run on a single pinned input. The producer is
// independent and can replace the latest observation during any branch.
type Stream interface {
	Begin(context.Context, uint64) (*evidencereader.Sample, error)
	Latest(context.Context, uint64) (*evidencereader.Sample, error)
	Ask(context.Context, string, int) (qwen4.Result, error)
	Barrier() error
	Verify(context.Context, string) (qwen4.Result, error)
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
	Read   Stage = "read"
	Decide Stage = "decide"
	Locate Stage = "locate"
)

type Inference struct {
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
	// Point is used only for pointer operations.
	Point Point `json:"point"`
}

func (p Proposal) trace(reason string) any {
	return struct {
		Proposal
		Point  *Point `json:"point,omitempty"`
		Reason string `json:"reason"`
	}{p, p.Op.point(p.Point), reason}
}

// TokenBudget records the request even when no valid answer was returned.
// NextLimit is the configured limit for this stage on its next occurrence.
type TokenBudget struct {
	Prompt    string  `json:"prompt,omitempty"`
	Partial   string  `json:"partial,omitempty"`
	Failure   string  `json:"error,omitempty"`
	Stage     Stage   `json:"stage"`
	Base      int     `json:"base"`
	Limit     int     `json:"limit"`
	NextLimit int     `json:"nextLimit"`
	Truncated bool    `json:"truncated"`
	Generated *int    `json:"generatedTokens,omitempty"`
	ElapsedMS float64 `json:"elapsedMs"`
}

type Turn struct {
	Budgets []TokenBudget `json:"tokenBudgets,omitempty"`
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
	}{plain(t), t.Op.point(t.Point)})
}

// A boundary may veto further work, never supply a model answer. The
// proposal is passed by value, and the sample is immutable.
type Boundary func(context.Context, Stage, *evidencereader.Sample, Proposal) error

// One owner advances the session. Input execution is asynchronous and
// there is no queue of decisions or tool requests.
type Session struct {
	journal     *Journal
	task        Task
	scope       Scope
	observeOnly bool // prompt only; the dispatch boundary enforces budgets
	stream      Stream
	nonce       string
	turns       uint64
	previous    FrameRef
	// A dispatch guard advances previous but has no language checkpoint.
	lastRead    FrameRef
	history     []memory
	epochStart  int
	priorInputs []string
	retryTokens map[Stage]int
	invocations map[string]bool
	pending     *Turn
	flight      *flight
	terminal    bool
}

func NewSession(task Task, stream Stream) (*Session, error) {
	if err := task.validate(); err != nil || stream == nil {
		return nil, ErrTask
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	return &Session{task: task, stream: stream, nonce: hex.EncodeToString(id[:]), invocations: make(map[string]bool)}, nil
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
		s.epochStart = len(s.history)
		s.lastRead = FrameRef{}
	}
	s.previous = now
	return nil
}

// Only model replies rejected before dispatch are eligible for replanning.
func invalidAnswer(err error) bool {
	return err == qwen4.ErrLimit || err == qwen4.ErrOutput || err == ErrOutput || err == ErrPoint
}

// Next runs at most one read, one decision and (for a pointer request)
// one location. A rebind can end a turn before Decide. Only a parsed decision
// reaches the Decide boundary. Backend and protocol failures are terminal.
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
	defer func() {
		if err != nil && !invalidAnswer(err) && err != errNoInputs && err != ErrStale && !errors.Is(err, ErrSuperseded) && !errors.Is(err, qwen4.ErrChanged) {
			s.terminal = true
		}
	}()
	p, err := s.stream.Begin(ctx, s.previous.Sequence)
	if err != nil {
		return t, err
	}
	if err = s.pin(p); err != nil {
		return t, err
	}
	s.turns++
	t.Sample = p
	t.Frame = s.previous
	t.ID = fmt.Sprintf("%s-%d", s.nonce, s.turns)
	var handle string
	ask := func(stage Stage, prompt string, limit int) (string, error) {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		base := limit
		limit = max(limit, s.retryTokens[stage])
		if s.journal != nil {
			if err := s.journal.appendEvent("inference.start", map[string]any{"id": t.ID, "frame": t.Frame, "stage": stage, "prompt": prompt, "limit": limit}, false); err != nil {
				return "", err
			}
		}
		res, e := s.stream.Ask(ctx, prompt, limit)
		if e == qwen4.ErrLimit {
			if s.retryTokens == nil {
				s.retryTokens = make(map[Stage]int)
			}
			s.retryTokens[stage] = min(256, limit*2)
		} else {
			delete(s.retryTokens, stage)
		}
		budget := TokenBudget{Prompt: prompt, Stage: stage, Base: base, Limit: limit, NextLimit: max(base, s.retryTokens[stage]), Truncated: e == qwen4.ErrLimit, ElapsedMS: res.ElapsedMS}
		if e != nil {
			budget.Failure = e.Error()
		}
		if res.Answer != nil {
			// Unparsed decisions can contain literal TEXT payloads.
			if stage != Decide && budget.Truncated {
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
			if stage != Read || source != s.lastRead || source.Sequence >= t.Frame.Sequence || res.VisionMS != 0 {
				return "", ErrFrame
			}
		}
		if res.Code != "" || res.Fatal || f == nil || f.Handle == "" || f.Evidence == nil || f.Evidence.Source == nil ||
			reference(*f.Evidence) != t.Frame || f.Digest != t.Frame.Digest || f.Width != p.Width || f.Height != p.Height || handle != "" && f.Handle != handle {
			return "", ErrFrame
		}
		handle = f.Handle
		a := res.Answer
		if a == nil || a.Finish != "stop" || a.Tokens < 1 || a.Tokens > limit || strings.TrimSpace(a.Text) == "" {
			return "", ErrOutput
		}
		if stage == Read {
			if a.Reused != 0 && res.ReusedImage == 0 {
				return "", ErrFrame
			}
			s.lastRead = t.Frame
		}
		t.Branches = append(t.Branches, Inference{Stage: stage, Answer: *a, ElapsedMS: res.ElapsedMS, VisionMS: res.VisionMS, ReusedImage: res.ReusedImage})
		if stage == Decide {
			// Until successfully parsed, a decision may contain arbitrary text.
			t.Branches[len(t.Branches)-1].Answer.Text = ""
		}
		return strings.TrimSpace(a.Text), ctx.Err()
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
	if t.Reading, err = ask(Read, s.readPrompt(), 40); err != nil {
		return t, err
	}
	if err = boundary(Read); err != nil {
		return t, err
	}
	prompt, err := s.decisionPrompt(t.Reading)
	if err != nil {
		return t, err
	}
	limit := 32
	if len(s.scope.ModifiedClicks) > 0 {
		limit = 96
	}
	if k := s.scope.Keyboard; k != nil {
		// Eight named keys can exceed the pointer decision budget.
		if len(k.Chords)+len(k.Holds) > 0 {
			limit = 96
		}
		if k.MaxTextChars > 0 {
			limit = min(256, max(limit, 16+4*k.MaxTextChars))
		}
	}
	answer, err := ask(Decide, prompt, limit)
	if err != nil {
		return t, err
	}
	if t.Decision, err = parseDecision(answer); err != nil {
		return t, err
	}
	if t.Op == Text {
		t.Branches[len(t.Branches)-1].Answer.Text = t.summary()
	} else {
		t.Branches[len(t.Branches)-1].Answer.Text = answer
	}
	if t.Op.Keyboard() && s.scope.Keyboard == nil {
		return t, ErrOutput
	}
	if t.Op == ModClick && len(s.scope.ModifiedClicks) == 0 {
		return t, ErrOutput
	}
	if err = boundary(Decide); err != nil {
		return t, err
	}
	if t.Op.Pointer() {
		coords, e := ask(Locate, locatePrompt(t.Target), 16)
		if e != nil {
			return t, e
		}
		if t.Point, err = parsePoint(coords, p.Width, p.Height); err != nil {
			return t, err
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
			s.priorInputs = append(s.priorInputs, fmt.Sprintf("%s: %s %s", m.Read, m.summary(), m.Target))
		}
	}
}

func (s *Session) note(t Turn, status string) {
	d := t.Decision
	d.Text = ""
	s.history = append(s.history, memory{t.Reading, d, status})
	// Bound by the prompt capacity, not a fixed number of turns.
	for len(s.history) > 1 {
		b, _ := json.Marshal(s.history)
		if len(b) <= 8192 {
			break
		}
		s.archive(s.history[:1])
		s.history = s.history[1:]
		s.epochStart = max(0, s.epochStart-1)
	}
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
	return s.block(id, vetoed+": outside authorization. Reassess or hand off.")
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
	if err := s.expect(id); err != nil {
		return err
	}
	if s.pending.Op != Handoff {
		return ErrPending
	}
	s.terminal = true
	s.pending = nil
	return nil
}

// Verify is available once, exclusively after DONE. It cannot inherit the
// decision transcript or take a caller-selected replacement condition.
func (s *Session) Verify(ctx context.Context, id string) (qwen4.Result, error) {
	if err := s.expect(id); err != nil {
		return qwen4.Result{}, err
	}
	if s.pending.Op != Done {
		return qwen4.Result{}, ErrPending
	}
	done := *s.pending
	pin := done.Sample
	s.pending = nil
	select {
	case <-pin.Invalid:
		return qwen4.Result{}, ErrSuperseded
	default:
	}
	r, err := s.stream.Verify(ctx, s.task.Condition)
	if err != nil {
		return r, err
	}
	if ctx.Err() != nil {
		return qwen4.Result{}, ctx.Err()
	}
	if r.Code != "" || r.Fatal || r.Frame == nil || r.Frame.Evidence == nil || r.Frame.Evidence.Source == nil || r.Answer == nil || r.Answer.Finish != "stop" || r.Answer.Reused != 0 || r.ReusedImage != 0 || strings.TrimSpace(r.Answer.Text) != r.Verdict || r.Verdict != "YES" && r.Verdict != "NO" && r.Verdict != "UNKNOWN" {
		return qwen4.Result{}, qwen4.ErrVerdict
	}
	h := r.Frame.Evidence
	if h.Kind != "frame" || h.Sequence <= pin.Sequence || h.ReaderID != pin.ReaderID || h.RunID != pin.RunID || h.Source.Epoch != pin.Source.Epoch || h.After <= 0 || h.CaptureStarted100ns <= h.After || h.Source.SystemRelativeTime <= h.After || h.SHA256 == "" || h.SHA256 != r.Frame.Digest {
		return qwen4.Result{}, ErrFrame
	}
	s.terminal = r.Verdict == "YES"
	if !s.terminal {
		s.note(done, "Visual verification: "+r.Verdict+". Reassess the latest screen against the guide.")
	}
	return r, nil
}
