package qwen4

import (
	"context"
	"errors"
	"slices"
	"testing"
)

type recordingGenerator struct {
	inputs        [][]byte
	before, after []string
}

func (g *recordingGenerator) Close() {}

func (g *recordingGenerator) Generate(_ context.Context, r ImageRequest) (Answer, error) {
	if r.Limit != 42 {
		return Answer{}, ErrRequest
	}
	var ids []byte
	for _, im := range r.Images {
		ids = append(ids, im.Pixels[0])
	}
	g.inputs = append(g.inputs, ids)
	g.before = append(g.before, r.Before)
	g.after = append(g.after, r.After)
	return Answer{Text: "READY"}, nil
}

func TestImageEnginePreservesOrderAndPinnedFrame(t *testing.T) {
	ctx := context.Background()
	s, _, window := stabilityFixture(t)
	g := &recordingGenerator{}
	s.session.engine = &imageEngine{ImageGenerator: g}
	if _, err := s.AskStability(ctx, window, "steady?", 42); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ask(ctx, "observe", 42); err != nil {
		t.Fatal(err)
	}
	p := DecisionPrompt{Prefix: "task\n", Current: "current", AfterImage: "decide"}
	if _, err := s.AskDecision(ctx, p, 42); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ask(ctx, "locate", 42); err != nil {
		t.Fatal(err)
	}
	if err := s.Barrier(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ask(ctx, "stale", 42); !errors.Is(err, ErrStale) {
		t.Fatal("expected stale frame after barrier", err)
	}
	if !slices.Equal(g.before, []string{"", "", "task\ncurrent", ""}) ||
		!slices.Equal(g.after, []string{"steady?", "observe", "decide", "locate"}) {
		t.Fatal("unexpected prompt placement", g.before, g.after)
	}
	for i, want := range [][]byte{{0, 1, 2, 3}, {3}, {3}, {3}} {
		if !slices.Equal(g.inputs[i], want) {
			t.Fatalf("request %d got frames %v, want %v", i, g.inputs[i], want)
		}
	}
}
