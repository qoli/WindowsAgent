package evidencehttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

// Exercise the Harness against the production recorder mux, selector, codec
// and TLS profiles. The only synthetic elements are WGC, QPC and run owner.
func TestHarnessReader(t *testing.T) {
	for _, direction := range []string{"listen", "connect"} {
		t.Run(direction, func(t *testing.T) {
			s, c := newPullFixture(t)
			var counter atomic.Int64
			counter.Store(100)
			s.counter = func() (int64, error) { return counter.Load(), nil }
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			c.acquisition = ctx
			tmp, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			addr := tmp.Addr().String()
			tmp.Close()
			remote, client, _ := pullCredentials(t, direction, addr)
			accept := direction == "connect"
			if accept {
				s.EnablePullConnect(remote)
			} else {
				l, err := remote.Listen()
				if err != nil {
					t.Fatal(err)
				}
				server := http.Server{Handler: s.PullHandler()}
				defer server.Close()
				go server.Serve(l)
			}
			peer, err := evidencereader.NewPeer(addr, accept, client.ServerName, client.RootCAs, client.Certificates[0])
			if err != nil {
				t.Fatal(err)
			}
			connected := make(chan int, 1)
			r, err := peer.Attach(ctx, "evr_test", 15, func() {
				go func() { connected <- local(s, "POST", "/v1/evidence/runs/evr_test/connect").Code }()
			})
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close(ctx)
			if accept && <-connected != 200 {
				t.Fatal("recorder connect failed")
			}
			if r.Lease().FPS != 15 || c.hub.Stats().LiveReaders != 1 {
				t.Fatal("missing reader")
			}
			pull := func(fresh bool, kind string) evidencepull.Header {
				t.Helper()
				h, err := r.Next(ctx, evidencereader.Options{MaxAgeMS: 500, Fresh: fresh})
				if err != nil || h.Kind != kind {
					t.Fatalf("wanted %s, got %s: %v", kind, h.Kind, err)
				}
				return h
			}
			publishNative(c, 1, 90, 1)
			first := pull(false, "frame")
			if first.Encoding != evidencepull.Encoding || first.After != 0 {
				t.Fatal("wrong native frame")
			}
			// Even a sample with a new compositor timestamp cannot satisfy a
			// receipt barrier if WGC had already started a wait before it.
			if h := pull(true, "empty"); h.After != 100 {
				t.Fatal("missing barrier")
			}
			counter.Store(120)
			publishTimed(c, 2, 99, 110, 1)
			if h := pull(false, "empty"); h.After != 100 {
				t.Fatal("lost barrier after empty")
			}
			at := time.Now().UTC().Truncate(time.Second)
			c.hub.Publish(videocapture.Tick{At: at, FPS: 15, Live: true}, videocapture.Sample{ScheduledAt: at, Stage: "fixture", Err: errors.New("capture miss")})
			if h := pull(false, "gap"); h.After != 100 || h.Stage != "fixture" {
				t.Fatal("lost gap")
			}
			publishNative(c, 3, 115, 3)
			same := pull(false, "frame")
			if same.After != 100 || same.Encoding != evidencepull.Unchanged || same.Source.Epoch != 3 || !bytes.Equal(first.Pixels, same.Pixels) {
				t.Fatal("reused old provenance")
			}
			publishNative(c, 4, 118, 2)
			if _, err = r.Next(ctx, evidencereader.Options{MaxAgeMS: 500}); !errors.Is(err, evidencereader.ErrBinding) {
				t.Fatalf("accepted epoch regression %v", err)
			}
			if err := r.Close(ctx); err != nil || c.hub.Stats().LiveReaders != 0 {
				t.Fatalf("leaked reader: %v", err)
			}
		})
	}
}

func TestStreamDiagnosticRoundTrip(t *testing.T) {
	s, c := newPullFixture(t)
	dir := t.TempDir()
	output, err := s.OpenStreamLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c.acquisition = ctx
	tmp, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := tmp.Addr().String()
	tmp.Close()
	remote, client, _ := pullCredentials(t, "listen", addr)
	l, err := remote.Listen()
	if err != nil {
		t.Fatal(err)
	}
	server := http.Server{Handler: s.PullHandler()}
	defer server.Close()
	go server.Serve(l)
	peer, err := evidencereader.NewPeer(addr, false, client.ServerName, client.RootCAs, client.Certificates[0])
	if err != nil {
		t.Fatal(err)
	}
	r, err := peer.Attach(ctx, "evr_test", 15, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close(ctx)
	// A stationary fixture clock cannot reach the compositor timestamp.
	publishTimed(c, 42, 99999999, 100000100, 1)
	feed, err := r.StartFeed(ctx, evidencereader.Options{MaxAgeMS: 500, WaitMS: 200}, func(context.Context, evidencepull.Header) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer feed.Stop()
	_, err = feed.Latest(ctx, 0)
	var failure *evidencereader.ServerError
	if !errors.As(err, &failure) || failure.Status != 500 || failure.Code != "EVIDENCE_STREAM_FAILED" || len(failure.DiagnosticID) != 32 || feed.Stats().DiagnosticID != failure.DiagnosticID {
		t.Fatalf("unmatched failure: %v %+v", err, feed.Stats())
	}
	data, err := os.ReadFile(filepath.Join(dir, "stream-diagnostics.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Msg, DiagnosticID, ReaderID, Stage, Error string
		Sequence                                  uint64
		PID                                       int
	}
	lines := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
	if len(lines) != 2 || json.Unmarshal(lines[0], &rec) != nil || rec.PID != os.Getpid() || rec.Msg != "EVIDENCE_STREAM_DIAGNOSTICS_READY" {
		t.Fatal("missing startup record")
	}
	if json.Unmarshal(lines[1], &rec) != nil || rec.Msg != failure.Code || rec.DiagnosticID != failure.DiagnosticID || rec.ReaderID != r.Lease().ReaderID || rec.Stage != "compositor_wait" || rec.Sequence != 42 || rec.Error != "Evidence clock did not reach the compositor time" {
		t.Fatal("unmatched server diagnostics")
	}
	t.Logf("HTTP %d %s diagnosticId=%s sequence=%d stage=%s", failure.Status, rec.Msg, rec.DiagnosticID, rec.Sequence, rec.Stage)
}
