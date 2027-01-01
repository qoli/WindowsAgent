//go:build darwin || linux

package qwen4

import (
	"context"
	"errors"
	"image"
	"io"
	"slices"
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
		"stability": p, "observe": remote, "locate": &next, "decide": remote, "proof": unused,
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

func TestToolCropsRebindAndRevocation(t *testing.T) {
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
	full, crop := &fixtureToolPlan{}, &fixtureToolPlan{}
	selectTool := bindToolFixture(t, s, map[string]EnginePlan{"observe": full, "inspect": crop})
	selectTool("observe")
	if _, err := s.Ask(ctx, "read", 42); err != nil {
		t.Fatal(err)
	}
	selectTool("inspect")
	if _, err := s.AskRegion(ctx, image.Rect(1, 0, 3, 2), "crop", 42); err != nil {
		t.Fatal(err)
	}
	selectTool("observe")
	if _, err := s.Ask(ctx, "again", 42); err != nil {
		t.Fatal(err)
	}
	if len(full.inputs) != 2 || full.inputs[0][0] != 0 || full.inputs[1][0] != 0 || len(crop.inputs) != 1 || crop.inputs[0][0] != 16 {
		t.Fatal("wrong view", full.inputs, crop.inputs)
	}
	close(m.invalid)
	selectTool("inspect")
	if _, err := s.Ask(ctx, "stale", 42); !errors.Is(err, ErrChanged) || len(crop.inputs) != 1 {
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
	if _, err := s.Verify(ctx, "read", 42); !errors.Is(err, ErrRequest) {
		t.Fatal(err)
	}
	selectTool("locate")
	if _, err := s.Ask(ctx, "read", 42); !errors.Is(err, broken.err) || good.starts != 0 || broken.starts != 1 {
		t.Fatal(err)
	}
}
