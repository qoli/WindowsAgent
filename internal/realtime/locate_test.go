package realtime

import (
	"context"
	"testing"

	"github.com/qoli/WindowsAgent/internal/qwen4"
)

type interruptedDestination struct{ *fakeLive }

func (s interruptedDestination) Ask(ctx context.Context, prompt string, limit int) (qwen4.Result, error) {
	if prompt == locatePrompt("slot") {
		return qwen4.Result{}, qwen4.ErrModelTransport
	}
	return s.fakeLive.Ask(ctx, prompt, limit)
}

func TestDisconnectDuringSecondLocateDiscardsWholeDrag(t *testing.T) {
	e, m, h := liveEpisodeFixture(t, "READY", "two items", "DRAG tile | slot", "300,500", "READY", "updated", "DONE")
	e.config.Scope = DesktopScope()
	s := interruptedDestination{m}
	e.stream, e.session.stream = s, s
	if err := e.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if a := e.result; a.End != "model_done" || a.Decisions != 2 || a.Discarded != 1 || a.ByStage[Locate].Requests != 2 ||
		a.Inputs != 0 || a.Receipts != 0 || h.preflight != 0 || h.calls != 0 || m.barriers != 1 || len(m.windows) != 2 {
		t.Fatal(a, h)
	}
}

func TestLocatePointInExplanation(t *testing.T) {
	for _, tc := range []struct {
		reply string
		want  Point
	}{
		{"[999, 0]", Point{999, 0}},
		{"The center is approximately **740,960**.", Point{740, 960}},
		{"The coordinates are approximately (900,300).", Point{900, 300}},
		{"Center:\n100,80\n", Point{100, 80}},
		{"First candidate (120,300), next (400,100).\r\n\r\n600, 500", Point{600, 500}},
		{"座標為（125， 775）。", Point{125, 775}},
		{"Answer: `[200, 550]`", Point{200, 550}},
	} {
		if got, err := parseLocatePoint(tc.reply, 1000, 1000); err != nil || got != tc.want {
			t.Errorf("%q: got %v, %v, want %v", tc.reply, got, err, tc.want)
		}
	}
}

func TestLocatePointRejectsInvalidOrAmbiguousAnswers(t *testing.T) {
	for _, reply := range []string{
		"unknown", "1,2\n3,4", "either (100,200) or (300,400)",
		"center: -12,50", "center: 1222,100", "(1,1000)", "12.1,1", "10,50.2",
		"[123,50)", "[[1,2]]", "1,2,3", "1, 2, 3", "candidate (2,3)\n\nNo final answer",
		"previous (1,2)\n\n1000,200", "bad\x00text 100,200",
	} {
		if got, err := parseLocatePoint(reply, 1000, 1000); err != ErrPoint {
			t.Errorf("accepted %q as %v", reply, got)
		}
	}
	if _, err := parsePoint("Answer: (100, 200).", 1000, 1000); err != ErrPoint {
		t.Fatal("literal point syntax changed")
	}
}

func TestLocateExplanationThroughSession(t *testing.T) {
	const source = "The center is (100,200)."
	const destination = "The center is on the right.\n\n**900,800**"
	e, m, _ := liveEpisodeFixture(t, "READY", "two items", "DRAG tile | slot", source, destination)
	tr, err := e.session.Next(context.Background(), allowBoundary)
	if err != nil || tr.Point != (Point{100, 100}) || tr.To != (Point{900, 400}) ||
		len(m.prompts) != 5 || len(tr.Branches) != 5 ||
		tr.Branches[3].Answer.Text != source || tr.Branches[4].Answer.Text != destination {
		t.Fatalf("unexpected Locate turn: %+v, %v", tr, err)
	}
}
