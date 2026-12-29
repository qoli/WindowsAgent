package evidencehttp

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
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
