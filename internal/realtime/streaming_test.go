package realtime

import (
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"sync"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/qwen4"
)

// Publish while Ask is in flight, with no foreground or reader change.
type changingScreen struct {
	*fakeLive
	mu          sync.Mutex
	latest      *evidencereader.Sample
	update      chan struct{}
	interrupted bool
	change      bool
}

func (f *changingScreen) Snapshot() (*evidencereader.Sample, <-chan struct{}, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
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
func (f *changingScreen) Ask(ctx context.Context, prompt string, n int) (qwen4.Result, error) {
	if f.current.Sequence != 1 || f.latest != nil {
		return f.synthetic.Ask(ctx, prompt, n)
	}
	b := f.frame(fixtureSample(2, 1, f.invalid))
	if f.change {
		b.Pixels = make([]byte, len(b.Pixels))
		b.SHA256 = fmt.Sprintf("%x", sha256.Sum256(b.Pixels))
	}
	f.mu.Lock()
	f.latest = b
	f.pixels = b.Pixels
	f.digest = b.SHA256
	close(f.update)
	f.update = nil
	f.mu.Unlock()
	if f.change {
		select {
		case <-ctx.Done():
			f.interrupted = true
			return qwen4.Result{}, ctx.Err()
		case <-time.After(time.Second):
			return f.result("HANDOFF", f.current), nil
		}
	}
	return f.result("CLICK thing", f.current), nil
}
func TestEpisodeReplacesSameForegroundInference(t *testing.T) {
	e, m, h := episodeFixture(t, "HANDOFF")
	f := &changingScreen{fakeLive: m, change: true, update: make(chan struct{})}
	e.session.stream = f
	e.stream = f
	if err := e.run(context.Background()); err != nil || !f.interrupted || h.calls != 0 || e.result.Discarded != 1 || m.current.Sequence != 2 || e.result.End != "handoff" {
		t.Fatal(err, f.interrupted, h.calls, e.result)
	}
}
func TestLocalizationUsesLatestEvenIfPixelsMatch(t *testing.T) {
	e, m, _ := episodeFixture(t, "500,500")
	f := &changingScreen{fakeLive: m, update: make(chan struct{})}
	e.session.stream = f
	tr, err := e.session.Next(context.Background(), allowBoundary)
	if err != nil || tr.Frame.Sequence != 2 || f.interrupted || tr.Op != Click {
		t.Fatal(err, tr.Frame)
	}
}

func TestScopedAnimationAndChangedCrop(t *testing.T) {
	e, f, _ := episodeFixture(t)
	p, _ := f.Begin(context.Background(), 0)
	q, _ := f.Latest(context.Background(), p.Sequence)
	q.Pixels = append([]byte(nil), p.Pixels...)
	clear(q.Pixels[:1000*30*4])
	q.SHA256 = fmt.Sprintf("%x", sha256.Sum256(q.Pixels))
	e.session.scope.Region = &Rect{0, 0, 500, 300}
	turn := Turn{Sample: p}
	if err := e.session.basis(&turn, nil).check(q); err != nil {
		t.Fatal("unrelated animation", err)
	}
	r := image.Rect(0, 470, 1000, 500)
	if e.session.basis(&turn, &r).check(q) != ErrSuperseded {
		t.Fatal("missed changed view")
	}
}
