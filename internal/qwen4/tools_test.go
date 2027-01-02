//go:build darwin || linux

package qwen4

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/videocapture"
)

type fixtureToolPlan struct {
	recordingGenerator
	starts, closes int
	err            error
}

func (*fixtureToolPlan) Identity() Identity { return Identity{} }

func (p *fixtureToolPlan) StartEngine(context.Context, io.Writer) (Engine, error) {
	p.starts++
	if p.err != nil {
		return nil, p.err
	}
	return NewImageEngine(p), nil
}

func (p *fixtureToolPlan) Close() { p.closes++ }

func bindToolFixture(t *testing.T, s *Stream, plans map[string]EnginePlan) func(string) {
	t.Helper()
	s.tools = NewToolEngine(plans, io.Discard).(*toolGroup)
	s.session.engine = nil
	t.Cleanup(s.tools.Close)
	return func(name string) {
		t.Helper()
		if err := s.SelectTool(name); err != nil {
			t.Fatal(err)
		}
	}
}

// Exercise real prompt framing and answer decoding on the same pinned pixels.
// No device, task guide or input dispatch is involved.
func TestNativeToolEffort(t *testing.T) {
	if os.Getenv("QWEN4_TOOL_EFFORT_ACCEPTANCE") != "1" {
		t.Skip("requires local GPU and private Qwen4 profile")
	}
	plan := func(w, h int, effort string, limit int) *Plan {
		t.Helper()
		p, err := Inspect(Config{
			ModelDir: os.Getenv("QWEN4_TEST_MODEL"), StrataProfile: os.Getenv("QWEN4_TEST_PROFILE"),
			Width: w, Height: h, ReasoningEffort: effort, MaxOutputTokens: limit,
		})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	low := plan(1312, 768, "low", 5120)
	plans := map[string]EnginePlan{
		"stability": plan(512, 288, "off", 1500), "observe": low, "decide": low, "locate": plan(1312, 768, "off", 4096),
	}
	s, _, window := stabilityFixture(t)
	for _, sample := range window {
		copy(sample.Pixels, []byte{0, 0, 255, 255})
	}
	selectTool := bindToolFixture(t, s, plans)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	const question = "What color is the image? Reply in one English word."
	for _, stage := range []string{"stability", "observe", "decide", "locate", "observe"} {
		selectTool(stage)
		id := plans[stage].Identity()
		var input ModelInput
		trace := WithInputTrace(ctx, func(m ModelInput) { input = m })
		var result Result
		var err error
		switch stage {
		case "stability":
			result, err = s.AskStability(trace, window, "What color are all four images? Reply in one English word.", id.MaxOutputTokens)
		case "decide":
			result, err = s.AskDecision(trace, DecisionPrompt{Prefix: "Identify the color.\n", Current: question}, id.MaxOutputTokens)
		default:
			result, err = s.Ask(trace, question, id.MaxOutputTokens)
		}
		if err != nil {
			t.Fatalf("%s: %v", stage, err)
		}
		suffix := "<think>"
		if id.ReasoningEffort == "off" {
			suffix += "</think>"
		}
		if !strings.HasSuffix(input.Text, suffix) || !strings.Contains(input.Text, "Reasoning effort is set to "+id.ReasoningEffort+".") || input.Limit != id.MaxOutputTokens {
			t.Fatalf("%s: wrong native template or limit", stage)
		}
		a := result.Answer
		if !strings.EqualFold(strings.TrimSpace(a.Text), "red") || id.ReasoningEffort == "off" && a.ReasoningTokens != 0 {
			t.Fatalf("%s: expected only the color", stage)
		}
		t.Logf("%s effort=%s limit=%d generated=%d reasoning=%d answer=red", stage, id.ReasoningEffort, input.Limit, a.Tokens, a.ReasoningTokens)
	}
}

func TestToolSwitchNativeAndRemote(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, _, window := stabilityFixture(t)
	p := simulatedPlan(t, "stability")
	p.workerKey = "fixture"
	next := *p
	next.identity.TimeoutMS = 5000
	next.identity.MaxOutputTokens = 9
	remote, unused := &fixtureToolPlan{}, &fixtureToolPlan{}
	selectTool := bindToolFixture(t, s, map[string]EnginePlan{
		"stability": p, "observe": remote, "locate": &next, "decide": remote, "unused": unused,
	})
	prompt := DecisionPrompt{Prefix: "a\n", Current: "a", AfterImage: "decide"}
	selectTool("stability")
	if s.FitsDecision(prompt, 12288) || s.tools.slots["stability"].worker.engine != nil {
		t.Fatal("context preflight must use the selected tokenizer before startup")
	}
	a, err := s.AskStability(ctx, window, "a", 5)
	if err != nil || a.Answer.Text != "yes" || a.VisionMS <= 0 {
		t.Fatal(err, a.Answer)
	}
	selectTool("observe")
	b, err := s.Ask(ctx, "read", 42)
	if err != nil || b.Frame != a.Frame || !s.FitsDecision(prompt, 12288) || b.Answer.Text != "READY" {
		t.Fatal(err, b.Answer)
	}
	selectTool("locate")
	c, err := s.Ask(ctx, "a", 9)
	if err != nil || c.Frame != a.Frame || c.Answer.Text != "a" || c.VisionMS != 0 {
		t.Fatal(err, c.Answer, c.VisionMS)
	}
	if s.tools.slots["stability"].worker.engine.(*Native).plan != &next {
		t.Fatal("shared worker lost request-specific settings")
	}
	selectTool("decide")
	d, err := s.AskDecision(ctx, prompt, 42)
	if err != nil || d.Frame != a.Frame || len(remote.inputs) != 2 ||
		!slices.Equal(remote.inputs[0], []byte{3}) || !slices.Equal(remote.inputs[1], []byte{3}) ||
		remote.before[1] != "a\na" || remote.after[1] != "decide" {
		t.Fatal(err, remote.inputs)
	}
	s.tools.Close()
	s.tools.Close()
	if remote.starts != 1 || remote.closes != 1 || unused.starts != 0 || unused.closes != 0 {
		t.Fatal("worker lifecycle", remote, unused)
	}
}

func TestToolRebindAndRevocation(t *testing.T) {
	ctx := context.Background()
	s, m, _, _ := testStream(t)
	m.publish(2, 1)
	p := m.last
	p.Width, p.Height, p.PixelFormat = 3, 3, videocapture.PixelFormatBGRX32BottomUp
	p.Pixels = make([]byte, 36)
	for i := range p.Pixels {
		p.Pixels[i] = byte(i)
	}
	if _, err := s.Begin(ctx, 1); err != nil {
		t.Fatal(err)
	}
	full, locator := &fixtureToolPlan{}, &fixtureToolPlan{}
	selectTool := bindToolFixture(t, s, map[string]EnginePlan{"observe": full, "locate": locator})
	selectTool("observe")
	if _, err := s.Ask(ctx, "read", 42); err != nil {
		t.Fatal(err)
	}
	selectTool("locate")
	if _, err := s.Ask(ctx, "locate", 42); err != nil {
		t.Fatal(err)
	}
	selectTool("observe")
	if _, err := s.Ask(ctx, "again", 42); err != nil {
		t.Fatal(err)
	}
	if len(full.inputs) != 2 || full.inputs[0][0] != 0 || full.inputs[1][0] != 0 || len(locator.inputs) != 1 || locator.inputs[0][0] != 0 {
		t.Fatal("wrong view", full.inputs, locator.inputs)
	}
	close(m.invalid)
	selectTool("locate")
	if _, err := s.Ask(ctx, "stale", 42); !errors.Is(err, ErrChanged) || len(locator.inputs) != 1 {
		t.Fatal("revoked frame reached another worker", err)
	}
}

func TestToolSelectionAndStartFailClosed(t *testing.T) {
	ctx := context.Background()
	s, _, _ := stabilityFixture(t)
	good, broken := &fixtureToolPlan{}, &fixtureToolPlan{err: errors.New("fixture unavailable")}
	selectTool := bindToolFixture(t, s, map[string]EnginePlan{"observe": good, "locate": broken})
	selectTool("observe")
	if err := s.SelectTool("unknown"); !errors.Is(err, ErrRequest) {
		t.Fatal(err)
	}
	if _, err := s.Ask(ctx, "read", 42); !errors.Is(err, ErrRequest) {
		t.Fatal(err)
	}
	selectTool("locate")
	if _, err := s.Ask(ctx, "read", 42); !errors.Is(err, broken.err) || good.starts != 0 || broken.starts != 1 {
		t.Fatal(err)
	}
}

func TestBrokenToolReleasesWorkerButKeepsFeed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	s, feed, _, _ := testStream(t)
	plan := simulatedPlan(t, "language")
	selectTool := bindToolFixture(t, s, map[string]EnginePlan{"observe": plan, "locate": plan})
	selectTool("observe")
	if r, err := s.Ask(ctx, "a", 5); err != nil || r.Answer.Text != "no" {
		t.Fatal("unexpected initial frame", err, r.Answer)
	}
	worker := s.tools.slots["observe"].worker
	first := worker.engine.(*Native)
	first.language.kill()
	selectTool("locate")
	if _, err := s.Ask(ctx, "a", 5); !errors.Is(err, ErrLanguage) {
		t.Fatal("expected broken language worker", err)
	}
	if worker.engine != nil || worker.key != 0 || first.language != nil || first.vision != nil {
		t.Fatal("failed worker or checkpoint retained")
	}
	if err := s.Barrier(); err != nil {
		t.Fatal(err)
	}
	feed.publish(2, 1)
	feed.last.Pixels[0] = 0 // the simulated encoder maps this new pixel to "yes"
	if _, err := s.Begin(ctx, 1); err != nil {
		t.Fatal(err)
	}
	selectTool("observe")
	r, err := s.Ask(ctx, "a", 5)
	if err != nil || r.Answer.Text != "yes" || r.Frame.Evidence.Sequence != 2 || r.ReusedImage != 0 || worker.engine == first {
		t.Fatal("new frame did not use a fresh worker", err, r)
	}
}
