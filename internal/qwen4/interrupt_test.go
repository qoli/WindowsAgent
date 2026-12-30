package qwen4

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise the production STOP path. Observe only token counts, the
// terminal response and timing. A partial decode must never escape ask.
func TestNativeQwen4Interrupt(t *testing.T) {
	ctx, n, images := nativePanels(t)
	first, err := replay(os.Getenv("QWEN4_CONVERSATION_DIR"), "preflight-1.png")
	if err != nil {
		t.Fatal(err)
	}
	next, err := replay(os.Getenv("QWEN4_CONVERSATION_DIR"), "preflight-2.png")
	if err != nil {
		t.Fatal(err)
	}
	key := uint64(0)
	read := func(image *visionInput, want string) {
		t.Helper()
		key++
		a, err := n.ask(ctx, branch{key: key, image: image, prompt: wordPrompt, limit: 12, independent: true})
		if err != nil || a.Reused != 0 || strings.TrimSpace(a.Text) != want {
			t.Fatalf("isolated read: %q reused=%d err=%v", a.Text, a.Reused, err)
		}
	}
	copy(n.features, images[0])
	read(nil, "START")
	// Negative entries are milliseconds from request start. Only -10
	// includes the MLX pass. The other cases start with features ready.
	// Positive entries cancel on the corresponding observed token.
	const detail = "Write a detailed 200 word description of this image, including its uses, layout, colors, text and design."
	for _, when := range []int{-10, -30, -250, 1, 4} {
		var drain, replace []float64
		for trial := 0; trial < 6; trial++ {
			copy(n.features, images[0])
			key++
			// The single owner has no successor on the wire during this call.
			raw := new(bytes.Buffer)
			prior := n.language.out
			n.language.out = bufio.NewReaderSize(io.TeeReader(prior, raw), 65536)
			work, cancel := context.WithCancel(ctx)
			var requested atomic.Int64
			var im *visionInput
			if when == -10 {
				im = &visionInput{width: first.Width, height: first.Height, pixels: first.pixels}
			}
			begin := time.Now()
			stop := func() { requested.Store(time.Since(begin).Microseconds()); cancel() }
			var timer *time.Timer
			if when < 0 {
				timer = time.AfterFunc(time.Duration(-when)*time.Millisecond, stop)
			}
			r, err := n.ask(work, branch{image: im, key: key, prompt: detail, limit: 100, onToken: func(count int) {
				if count == when {
					stop()
				}
			}})
			ms := elapsed(begin)
			if timer != nil {
				timer.Stop()
			}
			cancel()
			n.language.out = prior
			at := float64(requested.Load()) / 1000
			lines := strings.Split(strings.TrimSpace(raw.String()), "\n")
			done := strings.Fields(lines[len(lines)-1])
			if err != context.Canceled || r != (Answer{}) || at <= 0 || len(done) < 9 || done[0] != "DONE" || done[5] != "cancel" {
				t.Fatalf("point %d: request %.1f ms, response %v, unexpected STOP result", when, at, err)
			}
			if im != nil && im.elapsedMS <= at {
				t.Fatal("missed the vision worker")
			}
			generated, err := strconv.Atoi(done[1])
			if err != nil || when < 0 && generated != 0 || when > 0 && generated < when {
				t.Fatalf("wrong interruption window: target %d, generated %d", when, generated)
			}
			// The successor must acquire new features. Preloading its pixels
			// excludes disk, capture and transfer from both engine variants.
			read(&visionInput{width: next.Width, height: next.Height, pixels: next.pixels}, "NEXT")
			total := elapsed(begin) - at
			drain = append(drain, ms-at)
			replace = append(replace, total)
			t.Logf("point=%d trial=%d requested=%.1f ms drain=%.1f ms replacement=%.1f ms suppressed=%d", when, trial, at, ms-at, total, generated)
		}
		slices.Sort(drain)
		slices.Sort(replace)
		t.Logf("interruption=%d drain p50/max %.1f/%.1f ms, replacement p50/max %.1f/%.1f ms, clean successors=%d",
			when, (drain[2]+drain[3])/2, drain[5], (replace[2]+replace[3])/2, replace[5], len(drain))
	}
}
