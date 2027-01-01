package qwen4

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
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
		a, err := n.ask(ctx, branch{key: key, image: image, prompt: wordPrompt, limit: maxIPCOutputTokens, independent: true})
		if err != nil || a.Reused != 0 || strings.TrimSpace(a.Text) != want {
			t.Fatalf("isolated read: %q reused=%d err=%v", a.Text, a.Reused, err)
		}
	}
	copy(n.features, images[0])
	read(nil, "START")
	// Negative entries are milliseconds from request start. Only -10
	// includes the vision pass. The other cases start with features ready.
	// Positive entries cancel on the corresponding observed token.
	const detail = "Write a detailed 200 word description of this image, including its uses, layout, colors, text and design."
	for _, when := range []int{-10, -30, -250, 1, 4} {
		var drain, replace []float64
		for trial := 0; trial < 6; trial++ {
			copy(n.features, images[0])
			key++
			b := branch{key: key, prompt: detail, limit: 100}
			if when == -10 {
				b.image = &visionInput{width: first.Width, height: first.Height, pixels: first.pixels}
			}
			begin, at, delay, generated := cancelAt(t, ctx, n, b, when)
			// The successor must acquire new features. Preloading its pixels
			// excludes disk, capture and transfer from both engine variants.
			read(&visionInput{width: next.Width, height: next.Height, pixels: next.pixels}, "NEXT")
			total := elapsed(begin) - at
			drain = append(drain, delay)
			replace = append(replace, total)
			t.Logf("point=%d trial=%d requested=%.1f ms drain=%.1f ms replacement=%.1f ms suppressed=%d", when, trial, at, delay, total, generated)
		}
		slices.Sort(drain)
		slices.Sort(replace)
		t.Logf("interruption=%d drain p50/max %.1f/%.1f ms, replacement p50/max %.1f/%.1f ms, clean successors=%d",
			when, (drain[2]+drain[3])/2, drain[5], (replace[2]+replace[3])/2, replace[5], len(drain))
	}
}

// A negative point schedules STOP in milliseconds. A positive point
// cancels on that emitted token. Verify the wire record as well as the
// public result so a discarded normal completion cannot pass the test.
func cancelAt(t *testing.T, ctx context.Context, n *Native, b branch, when int) (begin time.Time, at, delay float64, generated int) {
	t.Helper()
	// The single owner has no successor on the wire during this call.
	raw := new(bytes.Buffer)
	prior := n.language.out
	n.language.out = bufio.NewReaderSize(io.TeeReader(prior, raw), 65536)
	work, cancel := context.WithCancel(ctx)
	var requested atomic.Int64
	begin = time.Now()
	stop := func() { requested.Store(time.Since(begin).Microseconds()); cancel() }
	var timer *time.Timer
	if when < 0 {
		timer = time.AfterFunc(time.Duration(-when)*time.Millisecond, stop)
	}
	b.onToken = func(count int) {
		if count == when {
			stop()
		}
	}
	r, err := n.ask(work, b)
	ms := elapsed(begin)
	if timer != nil {
		timer.Stop()
	}
	cancel()
	n.language.out = prior
	at = float64(requested.Load()) / 1000
	lines := strings.Split(strings.TrimSpace(raw.String()), "\n")
	done := strings.Fields(lines[len(lines)-1])
	if err != context.Canceled || r != (Answer{}) || at <= 0 || len(done) < 9 || done[0] != "DONE" || done[5] != "cancel" {
		t.Fatalf("point %d: request %.1f ms, response %v, unexpected STOP result", when, at, err)
	}
	if b.image != nil && b.image.elapsedMS <= at {
		t.Fatal("missed the vision worker")
	}
	generated, err = strconv.Atoi(done[1])
	if err != nil || when < 0 && generated != 0 || when > 0 && generated < when {
		t.Fatalf("wrong interruption window: target %d, generated %d", when, generated)
	}
	if !b.warm && done[8] != "0" {
		t.Fatal("unexpected prefix reuse on cancelled request")
	}
	return begin, at, ms - at, generated
}

// Vary STOP phase relative to layer groups. Fixed 30/250 ms triggers can
// systematically land just before (or just after) a submission boundary.
func TestNativeQwen4PrefillSweep(t *testing.T) {
	trace, err := os.CreateTemp(t.TempDir(), "metal-*.log")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { trace.Close() })
	ctx, n, images := nativePanelsWithLog(t, io.MultiWriter(os.Stderr, trace))
	words := []string{"START", "NEXT", "PASS"}
	key := uint64(0)
	read := func(idx int, warm bool) {
		t.Helper()
		copy(n.features, images[idx])
		a, err := n.ask(ctx, branch{key: key, prompt: wordPrompt, limit: maxIPCOutputTokens, warm: warm})
		reuse := 0
		if warm {
			reuse = n.plan.identity.PrefixTokens
		}
		if err != nil || a.Reused != reuse || strings.TrimSpace(a.Text) != words[idx] {
			t.Fatalf("key=%d screen=%d expected reuse=%d: %+v %v", key, idx, reuse, a, err)
		}
	}
	key++
	read(0, false)
	var samples []float64
	for i := range 40 {
		// Screen changes each time. Require a new pin after every STOP.
		key++
		copy(n.features, images[i%3])
		when := 20 + 8*((i*17)%40)
		_, at, ms, _ := cancelAt(t, ctx, n, branch{key: key, prompt: wordPrompt, limit: maxIPCOutputTokens}, -when)
		samples = append(samples, ms)
		key++
		read((i+1)%3, false)
		t.Logf("sweep request=%.1f ms drain=%.1f ms", at, ms)
	}
	slices.Sort(samples)
	t.Logf("prefill group=%d drain p50/p95/max %.1f/%.1f/%.1f ms, clean successors=%d", n.plan.identity.PrefillLayers, (samples[19]+samples[20])/2, samples[37], samples[39], len(samples))

	// Only a fully saved image may survive a cancelled text suffix. The
	// low-level probe deliberately reopens that checkpoint with the same
	// key. The live stream always revokes an interrupted decision handle.
	for i, when := range []int{30, 130, 235} {
		key++
		read(i, false)
		b := branch{key: key, prompt: strings.Repeat("Read the panel and confirm the visible label. ", 90) + wordPrompt, limit: maxIPCOutputTokens, warm: true}
		cancelAt(t, ctx, n, b, -when)
		read(i, true)
	}

	group := n.plan.identity.PrefillLayers
	if group > 0 && group <= 4 {
		// Deliberately retry the same key in the native probe. Changing keys
		// on every cancellation could hide a leaked partial checkpoint.
		key++
		copy(n.features, images[1])
		for _, when := range []int{65, 220, 110} {
			cancelAt(t, ctx, n, branch{key: key, prompt: wordPrompt, limit: maxIPCOutputTokens}, -when)
		}
		read(1, false)
		read(1, true)
	}

	// Join both stderr writers before checking the Metal layer boundaries.
	// DONE cancel alone also occurs when the original engine drains all layers.
	n.Close()
	if group == 0 || group == 40 {
		return
	}
	if _, err := trace.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	cuts := make(map[int]int)
	scanner := bufio.NewScanner(trace)
	for scanner.Scan() {
		const marker = "strata metal: PP stop "
		_, line, ok := strings.Cut(scanner.Text(), marker)
		if !ok {
			continue
		}
		var pos, rows, layers, total int
		_, err := fmt.Sscanf(line, "pos=%d rows=%d layers=%d/%d", &pos, &rows, &layers, &total)
		if err != nil || total != 40 || layers < 0 || layers >= total || layers%group != 0 || rows < 1 {
			t.Fatalf("invalid Metal stop %q", line)
		}
		if layers > 0 {
			cuts[pos]++
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	t.Logf("interior PP stops by starting position %v", cuts)
	if group <= 4 && (cuts[0] == 0 || cuts[n.plan.identity.PrefixTokens] == 0) {
		t.Fatal("expected interior stops in both the image and the text suffix")
	}
}
