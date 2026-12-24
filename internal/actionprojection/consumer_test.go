package actionprojection

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/eventstream"
)

type testSource struct {
	Source        // Short histories must not query the index.
	replay        bool
	subscriptions int
}

func (s *testSource) Health(context.Context) error { return nil }
func (s *testSource) LastSequence(context.Context) (uint64, error) {
	if s.replay {
		return 2, nil
	}
	return 0, nil
}
func (s *testSource) Replay(context.Context, uint64, int) ([]eventstream.Event, uint64, uint64, error) {
	return []eventstream.Event{{Sequence: 1}, {Sequence: 2}}, 2, 2, nil
}
func (s *testSource) Subscribe(_ context.Context, _ uint64, connected func(), apply func(eventstream.Event) error) error {
	s.subscriptions++
	connected()
	if err := apply(eventstream.Event{Sequence: 1}); err != nil {
		return err
	}
	return apply(eventstream.Event{Sequence: 2})
}

func TestRejectedSequenceStopsReplayAndSubscription(t *testing.T) {
	for _, replay := range []bool{true, false} {
		s := &testSource{replay: replay}
		count := 0
		apply := func(e eventstream.Event) error {
			count++
			if e.Sequence == 2 {
				return errors.New("unknown field")
			}
			return nil
		}
		c := New(s, apply, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), "fixture")
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		if err := c.Reconstruct(ctx, 0); err != nil {
			t.Fatal(err)
		}
		c.Follow(ctx, time.Millisecond, nil)
		cancel()
		state := c.State()
		if state.Cursor != 1 || state.FailedSequence != 2 || state.Connected || state.Status != "blocked" || count != 2 || s.subscriptions > 1 {
			t.Fatalf("replay=%v: %+v, attempted=%d", replay, state, count)
		}
	}
}
func TestHealthRequiresLiveWindowWithoutEvents(t *testing.T) {
	c := new(Consumer)
	c.setConnection(true)
	c.WindowTick()
	if c.State().Status != "ok" {
		t.Fatal(c.State())
	}
	c.lastPaint = time.Now().Add(-time.Minute)
	if c.State().Reason != "window_unresponsive" {
		t.Fatal(c.State())
	}
	r := httptest.NewRecorder()
	c.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if r.Code != 503 {
		t.Fatal(r.Code)
	}
	c.WindowTick()
	if c.State().Status != "ok" {
		t.Fatal("missing recovery")
	}
	for _, addr := range []string{"0.0.0.0:8794", "localhost:8794", "127.0.0.1:0", "192.0.2.1:8795"} {
		if closeHealth, err := c.Listen(addr); err == nil {
			closeHealth()
			t.Fatalf("accepted %q", addr)
		}
	}
}
