package watchdog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestObservationErrorsAlertAndClearWithoutTaskMutation(t *testing.T) {
	var mode, redirects atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/other" {
			redirects.Add(1)
			fmt.Fprint(w, `{"status":"ok"}`)
			return
		}
		switch mode.Load() {
		case 0:
			fmt.Fprint(w, `{"status":"ok"}`)
		case 1:
			w.WriteHeader(503)
			fmt.Fprint(w, `{"status":"failed"}`)
		case 2:
			w.Header().Set("Content-Length", "300")
			fmt.Fprint(w, `{"status":"ok"`)
		case 3:
			http.Redirect(w, r, "/other", 302)
		}
	}))
	defer srv.Close()
	cfg := progressConfig(t, 1)
	cfg.Targets[0].Probes[1].URL = srv.URL + "/healthz"
	o, err := NewTargetObserver(srv.Client(), &fakeProcessInspector{processes: []ProcessInfo{{PID: 7, SessionID: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	task := &fakeRecoverer{}
	e, err := NewEngine(cfg, o, task, &memoryStatusSink{}, slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	run := func(m int32) TargetStatus {
		mode.Store(m)
		if err := e.Cycle(context.Background()); err != nil {
			t.Fatal(err)
		}
		if task.calls != 0 {
			t.Fatal("uncertain observation triggered recovery")
		}
		return e.targets["event-stream"].status
	}
	if run(0).State != StateHealthy || run(1).ConsecutiveFailures != 1 {
		t.Fatal("invalid baseline")
	}
	for i := uint64(1); i <= 6; i++ {
		s := run(2)
		if s.State != StateObservationFailed || s.ConsecutiveFailures != 0 || s.ConsecutiveObservationErrors != i || s.ObservationErrors != i || s.ObservationAlert != (i >= 2) {
			t.Fatal(s)
		}
	}
	if s := run(1); s.ObservationAlert || s.ConsecutiveObservationErrors != 0 || s.ObservationErrors != 6 || s.ConsecutiveFailures != 1 {
		t.Fatal(s)
	}
	if s := run(3); s.State != StateObservationFailed || redirects.Load() != 0 || s.ConsecutiveFailures != 0 || s.ObservationErrors != 7 {
		t.Fatal(s)
	}
	if s := run(0); s.State != StateHealthy || s.ObservationAlert || s.ObservationErrors != 7 {
		t.Fatal(s)
	}
	for _, event := range []string{"watchdog_observation_alert", "watchdog_observation_alert_cleared"} {
		if strings.Count(logs.String(), `"msg":"`+event+`"`) != 1 {
			t.Fatal(logs.String())
		}
	}
}

func TestTargetObserverEnforcesSessionForInteractiveOnly(t *testing.T) {
	p := &fakeProcessInspector{}
	o, err := NewTargetObserver(&http.Client{}, p)
	if err != nil {
		t.Fatal(err)
	}
	probe := progressConfig(t, 1).Targets[0].Probes[0]
	for _, s := range []uint32{0, 1, 2} {
		p.processes = []ProcessInfo{{PID: 42, SessionID: s}}
		v, err := o.observeProcess(context.Background(), probe)
		if (err == nil) != (s == 1) || v.Healthy != (s == 1) {
			t.Fatal(s, v, err)
		}
		independent := probe
		no := false
		independent.RequireInteractiveSession = &no
		v, err = o.observeProcess(context.Background(), independent)
		if err != nil || !v.Healthy {
			t.Fatal(s, v, err)
		}
	}
	p.processes = []ProcessInfo{{PID: 42, SessionID: 1}, {PID: 43, SessionID: 1}}
	if _, err = o.observeProcess(context.Background(), probe); err == nil {
		t.Fatal("multiple processes treated as a recovery signal")
	}
}

type failedTransport struct{ err error }

func (r failedTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, r.err }

func TestTargetObserverSeparatesUnavailableFromUnknownTransport(t *testing.T) {
	p := progressConfig(t, 1).Targets[0].Probes[1]
	for _, cause := range []error{os.ErrPermission, io.ErrUnexpectedEOF, context.Canceled, errors.New("network stack unavailable")} {
		o, err := NewTargetObserver(&http.Client{Transport: failedTransport{cause}}, &fakeProcessInspector{})
		if err != nil {
			t.Fatal(err)
		}
		if v, err := o.observeHTTP(context.Background(), p); v.Healthy || !errors.Is(err, cause) {
			t.Fatal(cause, v, err)
		}
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p.URL = "http://" + l.Addr().String() + "/healthz"
	if err = l.Close(); err != nil {
		t.Fatal(err)
	}
	o, err := NewTargetObserver(&http.Client{Transport: &http.Transport{}}, &fakeProcessInspector{})
	if err != nil {
		t.Fatal(err)
	}
	if v, err := o.observeHTTP(context.Background(), p); err != nil || v.Healthy {
		t.Fatal("refused endpoint must remain unhealthy", v, err)
	}
}
