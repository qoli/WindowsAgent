package qwen4

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"
)

// Measure a best case for lookahead: the next input already exists and
// survives every guard. Include pixel and feature FIFO transfers in the timed region.
// Never swap feature slots while either worker might still be using one.
var overlapModes = [...]string{"serial", "prefill", "first-token"}

type overlapTrial struct {
	Schedule              string
	Case                  int
	Hit                   bool
	JointMS, NextVisionMS float64
	Answer                Answer
}

func runOverlap(ctx context.Context, n *Native, b branch, next *observation, dst []byte, mode int) (overlapTrial, error) {
	var x overlapTrial
	x.Schedule = overlapModes[mode]
	start := time.Now()
	vision := func() error {
		v := time.Now()
		err := n.encode(ctx, next.Width, next.Height, next.pixels, dst)
		x.NextVisionMS = elapsed(v)
		return err
	}
	var ready chan error
	launch := func() {
		ready = make(chan error, 1)
		go func() { ready <- vision() }()
	}
	switch mode {
	case 1:
		launch()
	case 2:
		b.onToken = func(count int) {
			if count == 1 {
				launch()
			}
		}
	}
	a, err := n.ask(ctx, b)
	var vErr error
	if ready != nil {
		vErr = <-ready
	} else if err == nil {
		if mode != 0 {
			return x, ErrLanguage
		}
		vErr = vision()
	}
	x.JointMS = elapsed(start)
	x.Answer = a
	if err != nil {
		return x, err
	}
	return x, vErr
}

func TestNativeQwen4Overlap(t *testing.T) {
	root := os.Getenv("QWEN4_LOCALIZATION_DIR")
	if os.Getenv("QWEN4_NATIVE_ACCEPTANCE") != "1" || root == "" {
		t.Skip("requires an exclusive M2 Ultra and the fixed localization replay")
	}
	cases, err := loadCases(root)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := Inspect(testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	n, err := plan.Start(ctx, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	index := func(k int) int { return (k*5 + k/len(cases)) % len(cases) }
	current, err := replay(root, cases[0].File)
	if err != nil {
		t.Fatal(err)
	}
	if err = n.prepare(ctx, current.Width, current.Height, current.pixels); err != nil {
		t.Fatal(err)
	}
	dst := make([]byte, len(n.features))
	var trials [len(overlapModes)][]overlapTrial
	var key uint64
	for k := -1; k < 36; k++ {
		i := index(max(0, k))
		next, err := replay(root, cases[index((k+1)%36)].File)
		if err != nil {
			t.Fatal(err)
		}
		var before string
		var ref [32]byte
		// Rotate the order within matched triples. Use a cold language key on
		// every trial, including when adjacent targets share a screenshot.
		for j := range overlapModes {
			mode := (j + max(0, k)) % len(overlapModes)
			key++
			x, err := runOverlap(ctx, n, branch{key: key, prompt: cases[i].prompt(), limit: maxIPCOutputTokens}, next, dst, mode)
			if err != nil || x.Answer.Reused != 0 {
				t.Fatalf("trial %d/%d: %+v %v", k, mode, x, err)
			}
			x.Case = i
			_, x.Hit = cases[i].score(x.Answer.Text, current.Width, current.Height)
			h := sha256.Sum256(dst)
			if j != 0 {
				if h != ref {
					t.Fatalf("trial %d: next image features diverged", k)
				}
				if x.Answer.Text != before {
					t.Errorf("trial %d: answers diverged %q vs %q", k, before, x.Answer.Text)
				}
			}
			ref, before = h, x.Answer.Text
			if k >= 0 {
				trials[mode] = append(trials[mode], x)
				line, _ := json.Marshal(x)
				t.Logf("overlap %s", line)
			}
		}
		n.features, dst = dst, n.features
		current = next
	}
	for i, rows := range trials {
		var combined, current []float64
		hits := 0
		for _, v := range rows {
			combined = append(combined, v.JointMS)
			current = append(current, v.Answer.LanguageMS)
			if v.Hit {
				hits++
			}
		}
		slices.Sort(combined)
		slices.Sort(current)
		t.Logf("schedule=%s hits=%d/36, language p50/p95 %.1f/%.1f ms, joint p50/p95 %.1f/%.1f ms", overlapModes[i], hits, (current[17]+current[18])/2, current[34], (combined[17]+combined[18])/2, combined[34])
		if hits < 34 {
			t.Errorf("mode %d below 34/36", i)
		}
	}
}
