package qwen4

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
)

func TestIdenticalImageRequiresSameBindingAndNativeBytes(t *testing.T) {
	prev := evidenceObservation(fixtureHeader(1, 1))
	prev.key, prev.warm, prev.pixels = 1, true, nil
	if !sameImage(prev, evidenceObservation(fixtureHeader(2, 1))) {
		t.Fatal("identical observation rejected")
	}
	for i, change := range []func(*evidencepull.Header){
		func(h *evidencepull.Header) { h.Kind = "gap" },
		func(h *evidencepull.Header) { h.Source = nil },
		func(h *evidencepull.Header) { h.RunID = "another" },
		func(h *evidencepull.Header) { h.ReaderID = "other" },
		func(h *evidencepull.Header) { h.Sequence = 1 },
		func(h *evidencepull.Header) { h.Width++ },
		func(h *evidencepull.Header) { h.Height++ },
		func(h *evidencepull.Header) { h.PixelFormat = "other" },
		func(h *evidencepull.Header) { h.Source.PID++ },
		func(h *evidencepull.Header) { h.Source.Epoch += 2 },
		func(h *evidencepull.Header) { h.Source.Monitor = "two" },
		func(h *evidencepull.Header) { h.Source.HDR = true },
		func(h *evidencepull.Header) { h.ForegroundExecutable = "Other.exe" },
		func(h *evidencepull.Header) { h.ForegroundPath = "other" },
		func(h *evidencepull.Header) { h.Source.Generation = "updated" },
		func(h *evidencepull.Header) { h.Source.RuleID = "other" },
		func(h *evidencepull.Header) { h.Source.RuleStatus = "matched" },
		func(h *evidencepull.Header) { h.SHA256 = "another" },
	} {
		next := fixtureHeader(2, 1)
		change(&next)
		if sameImage(prev, evidenceObservation(next)) {
			t.Errorf("accepted changed input %d", i)
		}
	}
}

func TestIdenticalImageReplacesTheSingleResidentBuffer(t *testing.T) {
	s, m, e, _ := testStream(t)
	s.reuseIdentical = true
	ctx := context.Background()
	// A -> B changes one channel of a single native pixel. Returning to A
	// needs a fresh encode. Only the last A may reuse its predecessor.
	for i, value := range []byte{1, 2, 1, 1} {
		seq := uint64(i + 2)
		m.publish(seq, 1)
		m.last.Pixels[0] = value
		m.last.SHA256 = fmt.Sprintf("%x", sha256.Sum256(m.last.Pixels))
		if _, err := s.Begin(ctx, seq-1); err != nil {
			t.Fatal(err)
		}
		r, err := s.Ask(ctx, "read", 12)
		if err != nil || e.calls[i].warm != (i == 3) || e.encodes != min(i+1, 3) {
			t.Fatalf("observation %d: %v, encodes %d", seq, err, e.encodes)
		}
		if i < 3 && (r.ReusedImage != 0 || e.calls[i].key != seq) || i == 3 && (r.ReusedImage != seq-1 || e.calls[i].key != seq-1) {
			t.Fatalf("stale image at %d: source %d key %d", seq, r.ReusedImage, e.calls[i].key)
		}
	}
}

func TestIdenticalImageUsesFreshHandleAndIsolatedProof(t *testing.T) {
	ctx := context.Background()
	s, m, e, r := testStream(t)
	s.reuseIdentical = true
	first, err := s.Ask(ctx, "read", 12)
	if err != nil || first.ReusedImage != 0 {
		t.Fatal(err)
	}
	if err = s.Barrier(); err != nil {
		t.Fatal(err)
	}
	m.publish(2, 1)
	if _, err = s.Begin(ctx, 1); err != nil {
		t.Fatal(err)
	}
	next, err := s.Ask(ctx, "different question", 12)
	if err != nil || e.encodes != 1 || next.ReusedImage != 1 || next.Frame.Handle == first.Frame.Handle || next.Frame.Evidence.Sequence != 2 || len(e.calls) != 2 || e.calls[0].key != e.calls[1].key || !e.calls[1].warm {
		t.Fatalf("bad reuse: %+v %v", next, err)
	}
	r.items = []evidencepull.Header{fixtureHeader(3, 1)}
	v, err := s.Verify(ctx, "the test is visible")
	if err != nil || e.encodes != 2 || v.ReusedImage != 0 || e.calls[2].warm || !e.calls[2].independent || e.calls[2].key == e.calls[0].key || s.previous != nil {
		t.Fatalf("verification reused a stale image: %+v %v", v, err)
	}
}

func TestIdenticalImageForgetsAnInterruptedCall(t *testing.T) {
	s, m, e, _ := testStream(t)
	s.reuseIdentical = true
	ctx := context.Background()
	if _, err := s.Ask(ctx, "read", 12); err != nil {
		t.Fatal(err)
	}
	e.started = make(chan struct{})
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	e.drain = make(chan struct{})
	go func() { <-e.started; cancel(); close(e.drain) }()
	if _, err := s.Ask(c, "wait", 12); err != context.Canceled || s.previous != nil {
		t.Fatal("kept an interrupted prefix", err)
	}
	m.publish(2, 1)
	if _, err := s.Begin(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ask(ctx, "read again", 12); err != nil || e.encodes != 2 || e.calls[2].warm {
		t.Fatal("revived interrupted work", err)
	}
}

// A new observation always crosses a barrier. Alternate the order of the
// matched pair. An untimed seed question makes the exact picture resident,
// but never supplies the label or the location requested by the test.
func TestNativeQwen4Identical(t *testing.T) {
	root := os.Getenv("QWEN4_LOCALIZATION_DIR")
	if os.Getenv("QWEN4_NATIVE_ACCEPTANCE") != "1" || root == "" {
		t.Skip("requires private targets and exclusive M2 Ultra")
	}
	cases, err := loadCases(root)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Inspect(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	n, err := p.Start(ctx, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	m := &manualFeed{}
	model, err := newSession(&Source{}, n)
	if err != nil {
		t.Fatal(err)
	}
	stream := &Stream{feed: m, session: model, reuseIdentical: true}
	defer stream.Close()
	var seq uint64
	var times [2][]float64
	var hits, formats [2]int
	for k := -1; k < 36; k++ {
		idx := (max(k, 0)*5 + max(k, 0)/len(cases)) % len(cases)
		c := cases[idx]
		img, err := replay(root, c.File)
		if err != nil {
			t.Fatal(err)
		}
		query := func(prompt string, epoch uint64) Result {
			t.Helper()
			if err := stream.Barrier(); err != nil {
				t.Fatal(err)
			}
			seq++
			m.publish(seq, epoch)
			h := &m.last.Header
			h.Width, h.Height, h.Pixels, h.SHA256 = img.Width, img.Height, img.pixels, img.Digest
			if _, err := stream.Begin(ctx, seq-1); err != nil {
				t.Fatal(err)
			}
			r, err := stream.Ask(ctx, prompt, 24)
			if err != nil || r.Frame.Evidence.Sequence != seq || r.Frame.Digest != img.Digest || r.Answer == nil {
				t.Fatal("bad observation", err)
			}
			return r
		}
		epoch := seq + 1
		seed := query("Is this a computer screenshot? Reply YES or NO.", epoch)
		if seed.Answer.Reused != 0 || seed.ReusedImage != 0 {
			t.Fatal("unexpected seed hit")
		}
		var baseline string
		for j := 0; j < 2; j++ {
			mode := (j + max(0, k)) % 2
			if mode == 0 {
				// The cold path has the same pixels in another foreground epoch.
				epoch++
			}
			r := query(c.prompt(), epoch)
			if r.Answer.Reused != mode*p.identity.PrefixTokens || (r.VisionMS == 0) != (mode == 1) || (mode == 1 && r.ReusedImage != seq-1) || (mode == 0 && r.ReusedImage != 0) {
				t.Fatalf("case %d mode %d reuse %d source %d", idx, mode, r.Answer.Reused, r.ReusedImage)
			}
			if j > 0 && baseline != r.Answer.Text {
				t.Fatalf("case %d changed answer", idx)
			}
			baseline = r.Answer.Text
			valid, hit := c.score(baseline, img.Width, img.Height)
			if strings.TrimSpace(baseline) == "" {
				t.Fatalf("case %d empty answer", idx)
			}
			if k >= 0 {
				if valid {
					formats[mode]++
				}
				if hit {
					hits[mode]++
				}
				times[mode] = append(times[mode], r.ElapsedMS)
				t.Logf("case=%d trial=%d exact=%t valid=%t hit=%t elapsed=%.1f vision=%.1f prefill=%.1f", idx, k, mode == 1, valid, hit, r.ElapsedMS, r.VisionMS, r.Answer.PrefillMS)
			}
		}
	}
	for i, v := range times {
		slices.Sort(v)
		t.Logf("exact=%t valid=%d/36 hits=%d/36 response p50/p95 %.1f/%.1f ms", i == 1, formats[i], hits[i], (v[17]+v[18])/2, v[34])
		if hits[i] < 34 {
			t.Error("below reference hit count")
		}
	}
}
