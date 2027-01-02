package evidencehttp

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/qwen4"
	"github.com/qoli/WindowsAgent/internal/realtime"
)

// The fixture only supplies model replies. The real feed, command parser,
// pointer request/receipt codec and episode state machine stay in the loop.
type scriptedPlan struct {
	t      *testing.T
	calls  int
	closed bool
}

func (p *scriptedPlan) Identity() qwen4.Identity {
	return qwen4.Identity{API: "fixture", Model: "test", ReasoningEffort: "medium", MaxOutputTokens: 321}
}
func (p *scriptedPlan) StartEngine(context.Context, io.Writer) (qwen4.Engine, error) {
	return qwen4.NewImageEngine(p), nil
}
func (p *scriptedPlan) Close() { p.closed = true }
func (p *scriptedPlan) Generate(_ context.Context, r qwen4.ImageRequest) (qwen4.Answer, error) {
	p.t.Helper()
	want := []struct {
		images           int
		contains, answer string
	}{
		{4, "Stability check", "WAIT"},
		{4, "Stability check", "READY"},
		{1, "Which button", "Blue fixture"},
		{1, "Blue fixture", "CLICK blue button"},
		{1, "blue button", "500,500"},
		{4, "Stability check", "READY"},
		{1, "Which button", "Green fixture"},
		{1, "Green fixture", "HANDOFF"},
	}
	if p.calls >= len(want) {
		p.t.Fatal("unexpected request")
	}
	step := want[p.calls]
	p.calls++
	if len(r.Images) != step.images || r.Limit != 321 || !strings.Contains(r.Before+r.After, step.contains) {
		p.t.Fatalf("request %d: %d images, limit %d", p.calls, len(r.Images), r.Limit)
	}
	for _, im := range r.Images {
		if im.Width != 2560 || im.Height != 1440 || len(im.Pixels) != 4*2560*1440 || (im.Pixels[0] == 1) != (p.calls > 5) {
			p.t.Fatal("wrong pinned frame", p.calls)
		}
	}
	return qwen4.Answer{Text: step.answer, Metrics: qwen4.Metrics{Prompt: 100, Tokens: 4, Finish: "stop"}}, nil
}

func TestConfiguredEngineEpisode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pixels := [][]byte{make([]byte, 2560*1440*4), make([]byte, 2560*1440*4)}
	pixels[1][0] = 1
	srv, c, index := replaySource(t, ctx, 2560, 1440, pixels)
	plan := &scriptedPlan{t: t}
	connected := make(chan int, 1)
	rt := realtime.Runtime{Plan: plan, Device: realtime.WindowsDevice{Peer: acceptancePeer(t, srv), Origin: panelHTTP(t, index, nil)}, RunID: "evr_test", FPS: 15, Listening: func() { go func() { connected <- local(srv, "POST", "/v1/evidence/runs/evr_test/connect").Code }() }}
	dir := filepath.Join(t.TempDir(), "episode")
	j, err := realtime.NewJournal(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := realtime.Config{Locators: []string{"locate-vlm"}, Task: realtime.Task{Goal: "Use the panel", Guide: "Which button is visible?\nSelect the fixture button.", Condition: "Test panel changed."}, Scope: realtime.Scope{Operations: []realtime.Operation{realtime.Click}, FullScreen: true}, Limits: realtime.Limits{Actions: 1, Decisions: 4}}
	a, err := realtime.Run(ctx, cfg, rt, j)
	if closeErr := j.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	if a.End != "handoff" || a.Waits != 1 || a.Receipts != 1 || a.Inputs != 1 || a.Accepted || plan.calls != 8 || !plan.closed || c.hub.Stats().LiveReaders != 0 || index.Load() != 1 || <-connected != 200 {
		t.Fatalf("%+v", a)
	}
	turns := replayTurns(t, dir)
	if len(turns) != 3 || turns[1].Op != realtime.Click || turns[2].Frame.Sequence <= turns[1].Frame.Sequence {
		t.Fatal("invalid turns")
	}
	for _, turn := range turns {
		for _, b := range turn.Budgets {
			if b.MaxTokens != 321 {
				t.Fatal("journal budget mismatch")
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	var m struct {
		Runtime   qwen4.Identity
		MaxTokens int
	}
	if err != nil || json.Unmarshal(data, &m) != nil || m.Runtime != plan.Identity() || m.MaxTokens != 321 {
		t.Fatal("manifest settings")
	}
}

// Model replies are synthetic. Run the actual tool switch, frame transport,
// request encoder, input adapter and post-receipt capture barrier.
type directModel struct {
	id     qwen4.Identity
	calls  int
	t      *testing.T
	closed bool
}

func (p *directModel) Identity() qwen4.Identity { return p.id }
func (p *directModel) StartEngine(context.Context, io.Writer) (qwen4.Engine, error) {
	return qwen4.NewImageEngine(p), nil
}
func (p *directModel) Close() { p.closed = true }
func (p *directModel) Generate(_ context.Context, r qwen4.ImageRequest) (qwen4.Answer, error) {
	p.t.Helper()
	p.calls++
	if r.Limit != p.id.MaxOutputTokens {
		p.t.Fatal("unexpected limit", r.Limit)
	}
	var answer string
	var afterReceipt bool
	switch p.id.API {
	case "qwen4":
		if len(r.Images) != 4 || !strings.Contains(r.After, "Stability check") || p.calls > 3 {
			p.t.Fatal("stability request", p.calls)
		}
		answer = []string{"WAIT", "READY", "READY"}[p.calls-1]
		afterReceipt = p.calls == 3
	case "openai-responses":
		if len(r.Images) != 1 || !strings.Contains(r.Before, "Fixture ACT") || strings.Contains(r.System, `"tool":"point"`) != (p.calls == 1) ||
			strings.Contains(r.Before+r.After+r.System, "Observe") || p.calls > 2 {
			p.t.Fatal("ACT request", p.calls)
		}
		afterReceipt = p.calls == 2
		if strings.Contains(r.System, `"action":"drag"`) {
			p.t.Fatal("advertised a drag outside the click-only scope")
		}
		answer = `{"action":"click","target":{"tool":"point","x":500,"y":500}}`
		if afterReceipt {
			if !strings.Contains(r.Before, "acknowledged, effect unverified") {
				p.t.Fatal("missing receipt")
			}
			answer = `{"action":"done"}`
		}
	default:
		p.t.Fatal("unexpected engine")
	}
	for _, im := range r.Images {
		if (im.Pixels[0] == 1) != afterReceipt {
			p.t.Fatal("wrong side of receipt barrier")
		}
	}
	return qwen4.Answer{Text: answer, Metrics: qwen4.Metrics{Prompt: 100, Tokens: 4, Finish: "stop"}}, nil
}

func TestDirectEpisode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pixels := [][]byte{make([]byte, 2560*1440*4), make([]byte, 2560*1440*4)}
	pixels[1][0] = 1
	srv, c, index := replaySource(t, ctx, 2560, 1440, pixels)
	stability := &directModel{t: t, id: qwen4.Identity{API: "qwen4", Model: "local-fixture", MaxOutputTokens: 128}}
	act := &directModel{t: t, id: qwen4.Identity{API: "openai-responses", Model: "remote-fixture", MaxOutputTokens: 5120}}
	plan, err := realtime.Direct.Plan(map[realtime.Stage]realtime.InferencePlan{realtime.Stability: stability, realtime.Act: act}, false)
	if err != nil {
		t.Fatal(err)
	}
	connected := make(chan int, 1)
	rt := realtime.Runtime{Plan: plan, Device: realtime.WindowsDevice{Peer: acceptancePeer(t, srv), Origin: panelHTTP(t, index, nil)}, RunID: "evr_test", FPS: 15, Listening: func() { go func() { connected <- local(srv, "POST", "/v1/evidence/runs/evr_test/connect").Code }() }}
	dir := filepath.Join(t.TempDir(), "episode")
	j, err := realtime.NewJournal(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := realtime.Config{Task: realtime.Task{Goal: "Use the panel", Guide: "Select the fixture button.", ActPrompt: "Fixture ACT", Condition: "Test panel changed."}, Scope: realtime.Scope{Operations: []realtime.Operation{realtime.Click}, FullScreen: true}, Limits: realtime.Limits{Actions: 1, Decisions: 4}}
	a, err := realtime.Run(ctx, cfg, rt, j)
	if closeErr := j.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	if a.End != "model_done" || a.Accepted || a.Waits != 1 || a.Receipts != 1 || a.Inputs != 1 || stability.calls != 3 || act.calls != 2 || !stability.closed || !act.closed || c.hub.Stats().LiveReaders != 0 || index.Load() != 1 || <-connected != 200 {
		t.Fatal(a)
	}
	turns := replayTurns(t, dir)
	if len(turns) != 3 || len(turns[0].Branches) != 1 || len(turns[1].Branches) != 2 || turns[1].Branches[1].Stage != realtime.Act ||
		turns[1].Branches[1].Frame != turns[1].StabilityFrames[3] || turns[1].Point != (realtime.Point{X: 1281, Y: 720}) || turns[2].Frame.Sequence <= turns[1].Frame.Sequence {
		t.Fatal("invalid direct turns")
	}
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	var m struct {
		Mode          realtime.Mode
		RuntimeSource realtime.Stage
		Runtime       qwen4.Identity
		Tools         map[realtime.Stage]qwen4.Identity
	}
	if err != nil || json.Unmarshal(data, &m) != nil || m.Mode != realtime.Direct || m.RuntimeSource != realtime.Act || m.Runtime != act.id || len(m.Tools) != 2 || m.Tools[realtime.Stability] != stability.id || m.Tools[realtime.Act] != act.id {
		t.Fatal(m, err)
	}
}
