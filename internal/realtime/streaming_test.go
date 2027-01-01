package realtime

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sync"
	"testing"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/qwen4"
)

// Publish while Ask is in flight, with no foreground or reader change.
type changingScreen struct {
	*fakeLive
	mu        sync.Mutex
	latest    *evidencereader.Sample
	update    chan struct{}
	change    bool
	snapshots int
}

func (f *changingScreen) Snapshot() (*evidencereader.Sample, <-chan struct{}, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshots++
	return f.latest, f.update, nil
}
func (f *changingScreen) Begin(ctx context.Context, after uint64) (*evidencereader.Sample, error) {
	if p, _, _ := f.Snapshot(); p != nil && p.Sequence > after {
		f.current = p
		f.seq = p.Sequence
		return p, nil
	}
	return f.fakeLive.Begin(ctx, after)
}

// WAIT establishes a new capture barrier. Only the next sample is eligible.
func (f *changingScreen) Barrier() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq = f.latest.Sequence
	f.latest = nil
	return f.synthetic.Barrier()
}
func (f *changingScreen) Ask(ctx context.Context, prompt string, n int) (qwen4.Result, error) {
	if f.current.Sequence != 1 || f.latest != nil {
		return f.synthetic.Ask(ctx, prompt, n)
	}
	last := uint64(2)
	if f.change {
		last = 66
	}
	for seq := uint64(2); seq <= last; seq++ {
		b := f.frame(fixtureSample(seq, 1, f.invalid))
		if f.change {
			b.Pixels = make([]byte, len(b.Pixels))
			b.Pixels[0] = byte(seq)
			b.SHA256 = fmt.Sprintf("%x", sha256.Sum256(b.Pixels))
		}
		f.mu.Lock()
		f.latest = b
		f.pixels = b.Pixels
		f.digest = b.SHA256
		close(f.update)
		f.update = make(chan struct{})
		f.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return qwen4.Result{}, err
		}
	}
	return f.synthetic.Ask(ctx, prompt, n)
}

// Multiple publications during one Ask must not restart it. The next
// request gets the latest post-WAIT frame, skipping all intermediate publications.
func TestLiveContinuousFramesDoNotCancelInference(t *testing.T) {
	e, m, h := liveEpisodeFixture(t, "loading", "WAIT", "ready", "DONE")
	f := &changingScreen{fakeLive: m, change: true, update: make(chan struct{})}
	e.stream = f
	e.session.stream = f
	if err := e.run(context.Background()); err != nil || e.result.Waits != 1 || e.result.Decisions != 2 || e.result.Discarded != 0 || len(f.prompts) != 4 || f.current.Sequence != 67 || h.calls != 0 || e.result.End != "model_done" {
		t.Fatal(err, e.result, f.current.Sequence)
	}
	// Begin and the final pre-Ask selection each read the slot once per turn.
	if f.snapshots != 4 {
		t.Fatalf("unexpected frame monitoring: %d snapshots", f.snapshots)
	}
}
func TestPinnedImageThroughBothLocations(t *testing.T) {
	for _, change := range []bool{false, true} {
		e, m, _ := liveEpisodeFixture(t, "two items", "DRAG tile | slot", "100,200", "900,800")
		f := &changingScreen{fakeLive: m, change: change, update: make(chan struct{})}
		e.session.stream = f
		tr, err := e.session.Next(context.Background(), allowBoundary)
		if err != nil || tr.Frame.Sequence != 1 || tr.Op != Drag || f.latest.Sequence <= 1 ||
			tr.Point != (Point{100, 100}) || tr.To != (Point{900, 400}) || len(tr.Branches) != 4 ||
			f.prompts[2] != locatePrompt("tile") || f.prompts[3] != locatePrompt("slot") {
			t.Fatal(err, tr.Frame, f.prompts)
		}
		for i, stage := range []Stage{Observe, Decide, Locate, Locate} {
			b := tr.Branches[i]
			if b.Stage != stage || b.Frame != tr.Frame || b.Region != nil {
				t.Fatal(i, b)
			}
		}
	}
}

type replaceBeforeAsk struct {
	*fakeLive
	replacement *evidencereader.Sample
}

func (f *replaceBeforeAsk) Snapshot() (*evidencereader.Sample, <-chan struct{}, error) {
	return f.replacement, nil, nil
}
func (f *replaceBeforeAsk) Begin(ctx context.Context, after uint64) (*evidencereader.Sample, error) {
	if after > 0 {
		f.current = f.replacement
		f.seq = f.current.Sequence
		return f.current, nil
	}
	p, err := f.fakeLive.Begin(ctx, 0)
	f.replacement = f.frame(fixtureSample(8, 1, f.invalid))
	return p, err
}
func TestLatestFrameBeforeObserve(t *testing.T) {
	e, m, _ := liveEpisodeFixture(t, "result", "DONE")
	f := &replaceBeforeAsk{fakeLive: m}
	e.session.stream = f
	tr, err := e.session.Next(context.Background(), allowBoundary)
	if err != nil || tr.Frame.Sequence != 8 || len(tr.Branches) != 2 || tr.Branches[0].Frame.Sequence != 8 || tr.Branches[1].Frame.Sequence != 8 || len(f.prompts) != 2 {
		t.Fatal(err, tr.Frame)
	}
}
