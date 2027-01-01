package qwen4

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func stabilityFixture(t *testing.T) (*Stream, *spyEngine, StabilityWindow) {
	t.Helper()
	s, m, e, _ := testStream(t)
	var window StabilityWindow
	for i := range window {
		m.publish(uint64(i+2), 1)
		m.last.Source.SystemRelativeTime = int64(i)
		m.last.Pixels[0] = byte(i)
		window[i] = m.last
	}
	if _, err := s.Begin(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	return s, e, window
}

func TestStabilityUsesFourImagesThenOnlyCurrent(t *testing.T) {
	ctx := context.Background()
	s, engine, window := stabilityFixture(t)
	engine.text = "READY"
	a, err := s.AskStability(ctx, window, "steady?", 12)
	if err != nil || len(engine.calls) != 1 || a.Frame.Evidence.Sequence != window[3].Sequence {
		t.Fatal(err, len(engine.calls))
	}
	first := engine.calls[0]
	if !first.independent || first.stability == nil || first.image == nil || first.image.pixels[0] != 3 {
		t.Fatal("missing independent four-image input")
	}
	seen := map[uint64]bool{first.key: true}
	for i, o := range first.stability.earlier {
		if o.key == 0 || seen[o.key] || o.pixels[0] != byte(i) || o.Evidence.Sequence != window[i].Sequence {
			t.Fatal("incorrect image or key", i)
		}
		seen[o.key] = true
	}
	b, err := s.Ask(ctx, "read", 12)
	if err != nil || len(engine.calls) != 2 || b.Frame != a.Frame {
		t.Fatal("lost current handle", err)
	}
	if next := engine.calls[1]; next.stability != nil || !next.warm || next.key != first.key || next.image != nil {
		t.Fatal("unexpected image after stability")
	}
}

func TestStabilityRejectsIncompleteOrStaleInput(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*StabilityWindow)
		want   error
	}{
		{"missing", func(w *StabilityWindow) { w[0] = nil }, ErrRequest},
		{"short pixels", func(w *StabilityWindow) { w[1].Pixels = nil }, ErrRequest},
		{"duplicate", func(w *StabilityWindow) { w[1] = w[0] }, ErrRequest},
		{"time reversal", func(w *StabilityWindow) { w[1].Source.SystemRelativeTime = 8 }, ErrRequest},
		{"other reader", func(w *StabilityWindow) { w[2].ReaderID = "other" }, ErrChanged},
		{"other binding", func(w *StabilityWindow) { w[1].Invalid = make(chan struct{}) }, ErrChanged},
		{"other foreground", func(w *StabilityWindow) { w[0].Source.PID++ }, ErrChanged},
		{"newest not pinned", func(w *StabilityWindow) { w[3] = w[2] }, ErrStale},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, engine, window := stabilityFixture(t)
			tc.change(&window)
			if _, err := s.AskStability(context.Background(), window, "steady?", 12); !errors.Is(err, tc.want) || len(engine.calls) != 0 {
				t.Fatal(err, len(engine.calls))
			}
		})
	}
}

func TestStabilityPromptHasFourOrderedVisionBlocks(t *testing.T) {
	tk := decisionTokenizer()
	ids, err := tk.stabilityPrompt("ok", 12)
	want := []int{startMessage}
	for range 4 {
		want = append(want, startVision, imagePad, endVision, '\n')
	}
	want = append(want, 'o', 'k', endMessage)
	if err != nil || !slices.Equal(ids, want) {
		t.Fatal(err, ids)
	}
	if _, err = tk.stabilityPrompt("<think>", 12); err == nil {
		t.Fatal(err)
	}
}

func TestStabilityReuseOnlyExactMatches(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		s, engine, window := stabilityFixture(t)
		s.reuseIdentical = enabled
		engine.text = "READY"
		for _, i := range []int{0, 2} {
			copy(window[i].Pixels, window[3].Pixels)
			window[i].SHA256 = window[3].SHA256
		}
		window[1].SHA256 = window[3].SHA256 // equal digest alone is insufficient
		if _, err := s.AskStability(context.Background(), window, "steady?", 12); err != nil {
			t.Fatal(err)
		}
		st := engine.calls[0].stability
		want := [3]int{}
		if enabled {
			want = [3]int{3, 0, 3}
		}
		if st.duplicateOf != want {
			t.Fatal(st.duplicateOf)
		}
	}
}

func TestStabilityResidentFourthSuppliesAllMatchingRecords(t *testing.T) {
	n := Native{features: []byte{7, 8}}
	g := generation{stability: &stabilityInput{duplicateOf: [3]int{3, 3, 3}}, features: make([]byte, 8)}
	if err := n.encodeStability(g); err != nil || !slices.Equal(g.features, []byte{7, 8, 7, 8, 7, 8, 7, 8}) {
		t.Fatal(err, g.features)
	}
}
