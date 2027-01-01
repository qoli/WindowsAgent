package qwen4

import (
	"bytes"
	"context"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

const wordPrompt = "Read the single word in the colored rectangle. Return only START, NEXT, PASS, FAIL or UNKNOWN."

// Use the same archived screens as the Go episode replay. Only these
// opt-in, offline tests may feed multiple images into one GENI request.
func nativePanels(t *testing.T) (context.Context, *Native, [][]byte) {
	t.Helper()
	return nativePanelsWithLog(t, os.Stderr)
}

func nativePanelsWithLog(t *testing.T, stderr io.Writer) (context.Context, *Native, [][]byte) {
	t.Helper()
	root := os.Getenv("QWEN4_CONVERSATION_DIR")
	if os.Getenv("QWEN4_NATIVE_ACCEPTANCE") != "1" || root == "" {
		t.Skip("requires private panel replay and exclusive M2 Ultra")
	}
	cfg := testConfig(t)
	cfg.ImageOnly = true // This probe measures a single checkpoint chain, including A → B → A.
	p, err := Inspect(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	n, err := p.Start(ctx, stderr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.Close)
	var images [][]byte
	for _, name := range []string{"preflight-1.png", "preflight-2.png", "proof.png"} {
		o, err := replay(root, name)
		if err != nil {
			t.Fatal(err)
		}
		if err = n.prepare(ctx, o.Width, o.Height, o.pixels); err != nil {
			t.Fatal(err)
		}
		images = append(images, slices.Clone(n.features))
	}
	return ctx, n, images
}

func TestNativeQwen4Incremental(t *testing.T) {
	ctx, n, images := nativePanels(t)
	tk := n.plan.tokenizer
	ask := func(r generation, wantReuse int) Answer {
		t.Helper()
		r.start = time.Now()
		tokens, m, err := n.generate(ctx, r)
		if err != nil || m.Finish != "stop" || m.Reused != wantReuse {
			t.Fatalf("expected prefix %d, got %+v: %v", wantReuse, m, err)
		}
		text, err := tk.decode(tokens)
		if err != nil {
			t.Fatal(err)
		}
		return Answer{Text: strings.TrimSpace(text), Metrics: m}
	}
	// ckpt=0 disables saving. Test that a different key, not just this
	// setting, is needed to isolate a fresh proof from an earlier picture.
	ids, err := tk.prompt(wordPrompt, maxIPCOutputTokens)
	if err != nil {
		t.Fatal(err)
	}
	r := generation{ids: ids, limit: maxIPCOutputTokens, pin: len(tk.prefix), keys: []uint64{1}, features: images[0]}
	first := ask(r, 0)
	r.pin = 0
	same := ask(r, len(tk.prefix))
	r.keys = []uint64{2}
	fresh := ask(r, 0)
	if first.Text != "START" || same.Text != first.Text || fresh.Text != first.Text {
		t.Fatal("checkpoint control changed the answer")
	}
	t.Logf("ckpt=0 same-key reuse %d, new-key reuse %d", same.Reused, fresh.Reused)

	// Pin a longer, exactly shared text prefix, with different suffixes.
	common := "This panel is shown during a user interface check. " + strings.Repeat("Please report the current state of this panel only. ", 9)
	read, err := tk.prompt(common+"\n"+wordPrompt, maxIPCOutputTokens)
	if err != nil {
		t.Fatal(err)
	}
	color, err := tk.prompt(common+"\nWhat is the color of the rectangle? Reply BLUE, GREEN or ORANGE only.", maxIPCOutputTokens)
	if err != nil {
		t.Fatal(err)
	}
	lcp := 0
	for lcp < min(len(read), len(color)) && read[lcp] == color[lcp] {
		lcp++
	}
	if lcp <= len(tk.prefix) {
		t.Fatal("missing common text prefix")
	}
	r = generation{ids: read, limit: maxIPCOutputTokens, pin: lcp, keys: []uint64{3}, features: images[0]}
	seed := ask(r, 0)
	r.ids = color
	branch := ask(r, lcp)
	r.features = images[1]
	r.keys = []uint64{4}
	other := ask(r, 0)
	r.features = images[0]
	r.keys = []uint64{3}
	back := ask(r, 0)
	if seed.Text != "START" || branch.Text != "BLUE" || other.Text != "ORANGE" || back.Text != "BLUE" {
		t.Fatal("wrong text or stale picture")
	}
	t.Logf("common text and picture %d, new picture %d, return %d", branch.Reused, other.Reused, back.Reused)

	// Compare extending the previous checkpoint to recomputing exactly the
	// same history, and to retaining just the current screen. Every mode
	// saves a usable image prefix. The older frames can influence the model
	// even when incremental and cold results are identical.
	const frames = 7
	words := []string{"START", "NEXT", "PASS"}
	colors := []string{"BLUE", "ORANGE", "GREEN"}
	var rolled [frames]Answer
	vision := tk.prefix[slices.Index(tk.prefix, startVision):]
	for kind, mode := range []string{"incremental", "cold-history", "current"} {
		base := (kind + 1) * 100
		prefix := slices.Clone(tk.prefix)
		var data [][]byte
		var keys []uint64
		previous, hits, equal := 0, 0, 0
		var samples []float64
		for i := 0; i < frames; i++ {
			if mode == "current" {
				data = nil
				keys = nil
			} else if i > 0 {
				prefix = append(tk.encode(slices.Clone(prefix), "\n"), vision...)
			}
			data = append(data, images[i%len(images)])
			keys = append(keys, uint64(base+i))
			if mode == "cold-history" {
				for j := range keys {
					keys[j] = uint64(base + i*frames + j)
				}
			}
			seq := tk.encode(slices.Clone(prefix), "\nOnly use the last image. "+wordPrompt)
			seq = append(seq, tk.suffix...)
			cmd := generation{limit: maxIPCOutputTokens, ids: seq, pin: len(prefix), keys: keys, features: bytes.Join(data, nil)}
			result := ask(cmd, previous)
			if mode == "incremental" {
				previous = cmd.pin
				rolled[i] = result
			}
			if result.Text == words[i%len(words)] {
				hits++
			}
			if result.Text == rolled[i].Text {
				equal++
			}
			if i > 0 {
				samples = append(samples, result.LanguageMS)
			}
			t.Logf("%s frame=%d expected=%s read=%s prefix=%d prompt=%d reused=%d prefill=%.1f language=%.1f",
				mode, i+1, words[i%len(words)], result.Text, cmd.pin, result.Prompt, result.Reused, result.PrefillMS, result.LanguageMS)
			// Keep the live read -> branch pattern and verify the pin really
			// reaches the end of the current image, even after an extension.
			q := tk.encode(slices.Clone(prefix), "\nOnly use the last image. What is the color of the rectangle? Reply BLUE, GREEN or ORANGE only.")
			cmd.ids = append(q, tk.suffix...)
			c := ask(cmd, cmd.pin)
			t.Logf("%s color=%s reused=%d", mode, c.Text, c.Reused)
			if c.Text != colors[i%len(colors)] {
				t.Errorf("%s frame %d color control failed", mode, i+1)
			}
		}
		slices.Sort(samples)
		t.Logf("mode=%s correct=%d/%d same-as-incremental=%d/%d language p50 after first %.1f ms", mode, hits, frames, equal, frames, (samples[2]+samples[3])/2)
		if mode == "current" && hits != frames {
			t.Error("current-screen controls failed")
		}
		if mode == "cold-history" && equal != frames {
			t.Error("incremental prefill changed an answer on the same history")
		}
	}
}
