package realtime

import (
	"context"
	"testing"
)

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

func TestLocateExplanationInDetailCrop(t *testing.T) {
	s, _ := fixtureSession(t, "DETAIL CLICK item", "Center: 999,999", "Local center: (0,0).")
	s.experimentalTools = true
	tr, err := s.Next(context.Background(), allowBoundary)
	if err != nil || tr.Coarse == nil || *tr.Coarse != (Point{999, 499}) || tr.Point != (Point{360, 140}) {
		t.Fatal(tr, err)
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
