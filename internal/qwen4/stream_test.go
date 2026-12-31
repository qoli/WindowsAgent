package qwen4

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
)

type manualFeed struct {
	last    *evidencereader.Sample
	invalid chan struct{}
	stop    bool
	err     error
}

func (m *manualFeed) publish(seq, epoch uint64) {
	if m.invalid == nil {
		m.invalid = make(chan struct{})
	}
	m.last = &evidencereader.Sample{Header: fixtureHeader(seq, epoch), Invalid: m.invalid}
}
func (m *manualFeed) Latest(_ context.Context, after uint64) (*evidencereader.Sample, error) {
	if m.last == nil || m.last.Sequence <= after {
		return nil, ErrNoFrame
	}
	return m.last, nil
}
func (m *manualFeed) Refresh(ctx context.Context, after uint64) (*evidencereader.Sample, error) {
	return m.Latest(ctx, after)
}
func (m *manualFeed) Stats() evidencereader.FeedStats { return evidencereader.FeedStats{} }
func (m *manualFeed) Stop() error                     { m.stop = true; return m.err }
func (m *manualFeed) Err() error                      { return m.err }
func (m *manualFeed) Barrier() error {
	if m.invalid != nil {
		close(m.invalid)
	}
	m.invalid = nil
	m.last = nil
	return m.err
}

type joinedReader struct {
	fixtureReader
	owner *manualFeed
}

func (r *joinedReader) Next(ctx context.Context, opt evidencereader.Options) (evidencepull.Header, error) {
	if !r.owner.stop {
		return evidencepull.Header{}, ErrBusy
	}
	return r.fixtureReader.Next(ctx, opt)
}

func testStream(t *testing.T) (*Stream, *manualFeed, *spyEngine, *joinedReader) {
	t.Helper()
	m := &manualFeed{}
	m.publish(1, 1)
	r := &joinedReader{owner: m}
	e := &spyEngine{text: "YES"}
	s, err := newSession(&Source{reader: r}, e)
	if err != nil {
		t.Fatal(err)
	}
	st := &Stream{feed: m, session: s}
	if _, err = st.Begin(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	return st, m, e, r
}

func TestStreamBranchesRemainPinnedAndProofJoins(t *testing.T) {
	s, m, e, r := testStream(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		m.publish(uint64(2+i), 1)
		z, err := s.Ask(ctx, "private decision", 12)
		if err != nil || z.Frame.Evidence.Sequence != 1 || z.Frame.Evidence.Pixels != nil || e.encodes != 1 || e.calls[i].warm != (i > 0) {
			t.Fatalf("branch %d: %+v %v", i, z, err)
		}
	}
	latest, err := s.Latest(ctx, 1)
	if err != nil || latest.Sequence != 4 {
		t.Fatal(err)
	}
	if err := s.Barrier(); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Ask(ctx, "old", 12); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	m.publish(6, 1)
	if _, err = s.Begin(ctx, 4); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Ask(ctx, "next", 12); err != nil || e.encodes != 2 || e.calls[3].warm || e.calls[0].key == e.calls[3].key {
		t.Fatalf("barrier leaked prefix: %v", err)
	}
	var gap, empty evidencepull.Header
	gap.Kind, empty.Kind = "gap", "empty"
	r.items = []evidencepull.Header{empty, gap, fixtureHeader(8, 1)}
	s.proofMaxAgeMS = 1700
	z, err := s.Verify(ctx, "A panel is visible.")
	if err != nil || z.Verdict != "YES" || z.Frame.Evidence.Sequence != 8 || e.encodes != 3 || !m.stop {
		t.Fatalf("proof: %+v %v", z, err)
	}
	if len(r.opts) != 3 || r.opts[0].MaxAgeMS != 1700 || r.opts[2].MaxAgeMS != 1700 || !r.opts[0].Fresh || r.opts[1].Fresh || r.opts[2].Fresh {
		t.Fatal("bad fresh barrier")
	}
	b := e.calls[4]
	if b.warm || !b.independent || strings.Contains(b.prompt, "private") || b.key == e.calls[3].key {
		t.Fatal("proof leaked decision state")
	}
	if _, err = s.Begin(ctx, 0); err != ErrInactive {
		t.Fatal(err)
	}
	if _, err = s.Verify(ctx, "another"); err != ErrInactive {
		t.Fatal(err)
	}
}

func TestStreamRevokesLateAnswer(t *testing.T) {
	s, m, e, _ := testStream(t)
	e.started = make(chan struct{})
	e.drain = make(chan struct{})
	go func() {
		<-e.started
		m.Barrier()
		m.publish(3, 3)
		close(e.drain)
	}()
	z, err := s.Ask(context.Background(), "wait", 12)
	if err != ErrChanged || z.Answer != nil || s.session.current != nil {
		t.Fatalf("late publish: %+v %v", z, err)
	}
	if _, err = s.Begin(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Ask(context.Background(), "read", 12); err != nil || e.calls[1].warm {
		t.Fatalf("new epoch: %v", err)
	}
}

func TestStreamFailureIsTerminal(t *testing.T) {
	s, _, e, _ := testStream(t)
	e.fail = ErrVision
	if _, err := s.Ask(context.Background(), "read", 12); err != ErrVision {
		t.Fatal(err)
	}
	if _, err := s.Begin(context.Background(), 0); err != ErrInactive {
		t.Fatal(err)
	}
	s, m, _, _ := testStream(t)
	m.err = evidencereader.ErrTransport
	if _, err := s.Ask(context.Background(), "read", 12); err != m.err {
		t.Fatal(err)
	}
	if err := s.Close(); err != m.err {
		t.Fatal(err)
	}
}
