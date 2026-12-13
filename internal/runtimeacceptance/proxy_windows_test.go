//go:build windows

package runtimeacceptance

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/eventstream"
)

// Pause the acknowledgement of a specific durable event. This lets the
// desktop test replace files, cancel or interrupt a process at an observed
// boundary without relying on a fixed sleep or the speed of the PC.
type barrier struct {
	kind      string
	committed chan eventstream.Event
	resume    chan struct{}
	once      sync.Once
}

func (b *barrier) release() { b.once.Do(func() { close(b.resume) }) }
func (b *barrier) wait(t *testing.T, id string) {
	t.Helper()
	select {
	case e := <-b.committed:
		if e.CorrelationID != id {
			t.Fatal("barrier observed an unrelated invocation")
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("missing durable %s", b.kind)
	}
}

type faultProxy struct {
	url         string
	next        atomic.Pointer[barrier]
	completions atomic.Int32
}

func (p *faultProxy) pause(t *testing.T, kind string) *barrier {
	t.Helper()
	b := &barrier{kind: kind, committed: make(chan eventstream.Event, 1), resume: make(chan struct{})}
	if !p.next.CompareAndSwap(nil, b) {
		t.Fatal("previous barrier still pending")
	}
	t.Cleanup(b.release)
	return b
}

func (f *fixture) proxy(t *testing.T) *faultProxy {
	t.Helper()
	target, err := url.Parse("http://" + f.events)
	requireOK(t, err)
	p := &faultProxy{}
	proxy := httputil.NewSingleHostReverseProxy(target)
	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	proxy.Transport = transport
	proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(http.StatusBadGateway) }
	proxy.ModifyResponse = func(r *http.Response) error {
		if r.Request.Method != http.MethodPost || r.StatusCode != http.StatusCreated {
			return nil
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, eventstream.MaxEventBytes+1))
		r.Body.Close()
		if err != nil {
			return err
		}
		var event eventstream.Event
		if err = json.Unmarshal(raw, &event); err != nil {
			return err
		}
		if event.Type == "action.completed" && p.completions.Add(1) == 1 {
			return errors.New("injected loss of committed terminal response")
		}
		if b := p.next.Load(); b != nil && b.kind == event.Type && p.next.CompareAndSwap(b, nil) {
			b.committed <- event
			select {
			case <-b.resume:
			case <-r.Request.Context().Done():
				return r.Request.Context().Err()
			case <-time.After(10 * time.Second):
				return errors.New("test acknowledgement barrier expired")
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		return nil
	}
	server := httptest.NewServer(proxy)
	t.Cleanup(server.Close)
	p.url = server.URL
	return p
}
