package evidencehttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidence"
	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencestream"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

const pullRoot = "/v1/evidence/runs/evr_test/readers"

func newPullFixture(t *testing.T) (*Server, *fakeRunControl) {
	t.Helper()
	c := newFakeRunControl()
	t.Cleanup(c.hub.Close)
	end := time.Now().UTC().Add(time.Minute)
	c.runs["evr_test"] = evidence.RunStatus{RunID: "evr_test", State: evidence.RunRecording, EndsAt: &end, EventSyncHz: 1, RecordingFPS: 1}
	s, err := New(openStore(t), fakeDecoder{}, testToken, time.Minute, c)
	if err != nil {
		t.Fatal(err)
	}
	s.counter = func() (int64, error) { return 100000000, nil }
	return s, c
}

func local(s *Server, method, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w
}

func attach(t *testing.T, s *Server) string {
	t.Helper()
	w := local(s, "POST", pullRoot+"?fps=15")
	var body struct {
		ReaderID, Frame, Protocol, Encoding string
		FPS, IdleSeconds                    int
	}
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Protocol != "windows-evidence-pull-v1" || body.Encoding != evidencepull.Encoding || body.FPS != 15 || body.IdleSeconds != int(s.readers.idle/time.Second) || body.Frame != w.Header().Get("Location")+"/frame" || !strings.HasPrefix(body.ReaderID, "evp_") || body.Frame != pullRoot+"/"+body.ReaderID+"/frame" {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	return body.ReaderID
}

func publishNative(c *fakeRunControl, seq uint64, stamp int64, epoch uint64) {
	publishTimed(c, seq, stamp, stamp, epoch)
}

func publishTimed(c *fakeRunControl, seq uint64, started, stamp int64, epoch uint64) {
	at := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC).Add(time.Duration(seq) * time.Second)
	src := &videocapture.Source{Width: 2, Height: 2, CaptureSlot: at, SystemRelativeTime: stamp, Epoch: epoch, Monitor: "primary", PID: 55, RuleStatus: "unmatched"}
	frame := &videocapture.Frame{Source: src, CaptureStarted100ns: started, ForegroundExecutable: "Test.exe", ForegroundPath: `C:\Test.exe`, Sequence: seq,
		ScheduledAt: at, ObservedAt: at, Width: 1920, Height: 1080, PixelFormat: videocapture.PixelFormatBGRX32BottomUp,
		NativePixels: []byte{8, 1, 250, 255, 0, 218, 92, 255, 9, 43, 2, 255, 168, 112, 7, 255}}
	c.hub.Publish(videocapture.Tick{At: at, FPS: 15, Live: true}, videocapture.Sample{Frame: frame, ScheduledAt: at})
}

func decode(t *testing.T, w *httptest.ResponseRecorder, id string, known []byte) evidencepull.Header {
	t.Helper()
	if w.Code != 200 || w.Header().Get("Content-Type") != evidencepull.ContentType || w.Header().Get("Content-Length") != fmt.Sprint(w.Body.Len()) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Header())
	}
	h, err := evidencepull.Read(w.Body, "evr_test", id, known)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestPullDemandAndFreshBarrier(t *testing.T) {
	s, c := newPullFixture(t)
	id := attach(t, s)
	path := pullRoot + "/" + id + "/frame"
	if w := local(s, "GET", path+"?waitMs=0"); w.Code != 204 || w.Body.Len() != 0 {
		t.Fatal(w.Code)
	}
	for i := uint64(1); i <= 8; i++ {
		publishNative(c, i, 90000002+int64(i), 1)
	}
	h := decode(t, local(s, "GET", path), id, nil)
	if h.Sequence != 8 || h.Replaced != 7 || h.Width != 2 || h.Encoding != evidencepull.Encoding || h.Pixels[0] != 8 {
		t.Fatal(h)
	}
	if w := local(s, "GET", path+"?waitMs=1"); w.Code != 204 {
		t.Fatal("replayed old observation")
	}
	// A buffered image at the barrier and a newer image with an old
	// sequence are both ineligible. Publish the next on each clock read.
	publishNative(c, 9, 100000000, 1)
	count := 0
	s.counter = func() (int64, error) {
		count++
		if count == 2 {
			publishNative(c, 10, 100000001, 2)
		}
		if count == 3 {
			publishNative(c, 11, 100000002, 3)
		}
		if count == 1 {
			return 100000000, nil
		}
		return 100000100, nil
	}
	w := local(s, "GET", path+"?fresh=1&afterSequence=10&knownSha256="+h.SHA256)
	n := decode(t, w, id, h.Pixels)
	if n.Source.Epoch != 3 || n.Sequence != 11 || n.Discarded != 2 || n.After != 100000000 || n.Source.SystemRelativeTime <= n.After || n.Bytes != 0 || n.Encoding != evidencepull.Unchanged || !bytes.Equal(n.Pixels, h.Pixels) {
		t.Fatal(n)
	}
	if w.Header().Get("X-Evidence-After100ns") != "100000000" {
		t.Fatal("barrier absent")
	}
	publishNative(c, 12, 100000002, 3)
	if w := local(s, "GET", path+"?after100ns=100000002&waitMs=0"); w.Code != 204 {
		t.Fatal("equal compositor time passed barrier")
	}
	c.hub.Publish(videocapture.Tick{At: time.Now().UTC(), FPS: 15, Live: true}, videocapture.Sample{Stage: "native_readback", Err: errors.New("not available")})
	gap := decode(t, local(s, "GET", path), id, nil)
	if gap.Kind != "gap" || gap.Stage != "native_readback" || gap.Pixels != nil {
		t.Fatal(gap)
	}
	if w := local(s, "DELETE", pullRoot+"/"+id); w.Code != 204 || c.hub.Stats().LiveFPS != 0 || c.runs["evr_test"].State != evidence.RunRecording {
		t.Fatal("detach changed run")
	}
	if w := local(s, "GET", path); w.Code != 404 {
		t.Fatal("reused detached reader")
	}
}

func TestPullBoundariesAndFailures(t *testing.T) {
	s, c := newPullFixture(t)
	for _, suffix := range []string{"", "?fps=0", "?fps=31", "?fps=04", "?fps=1.5", "?fps=7&fps=7", "?fps=1&recordingFps=30", "?fps=1&bad=%xy"} {
		if w := local(s, "POST", pullRoot+suffix); w.Code != 400 {
			t.Fatal(suffix, w.Code)
		}
	}
	id := attach(t, s)
	path := pullRoot + "/" + id + "/frame"
	for _, q := range []string{"after100ns=-1", "after100ns=9223372036854775808", "afterSequence=1&afterSequence=2", "maxAgeMs=0", "maxAgeMs=5001", "waitMs=5001", "waitMs=2.5", "waitMs=+1", "fresh=false", "fresh=1&after100ns=1", "knownSha256=", "knownSha256=" + strings.Repeat("X", 64), "unknown=5", "bad=%xy"} {
		if w := local(s, "GET", path+"?"+q); w.Code != 400 {
			t.Fatal(q, w.Code)
		}
	}
	for _, tc := range []struct{ method, path string }{{"POST", pullRoot + "?fps=5"}, {"GET", path}, {"DELETE", pullRoot + "/" + id}} {
		for _, body := range []string{"", "data"} {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(body))
			want := 401
			if body != "" {
				req.Header.Set("Authorization", "Bearer "+testToken)
				want = 400
			}
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, req)
			if w.Code != want {
				t.Fatal(tc.method, w.Code)
			}
		}
	}
	if w := local(s, "HEAD", path); w.Code != 400 {
		t.Fatal("HEAD consumed frame")
	}
	if w := local(s, "POST", strings.Replace(pullRoot, "evr_test", "evr_missing", 1)+"?fps=5"); w.Code != 404 {
		t.Fatal("unbound reader")
	}
	publishNative(c, 1, 1, 1)
	if w := local(s, "GET", path+"?waitMs=0"); w.Code != 204 {
		t.Fatal("expired pixels")
	}
	publishNative(c, 2, 100000000, 1)
	now := int64(100000000)
	s.counter = func() (int64, error) { now += 10001; return now, nil }
	if w := local(s, "GET", path+"?maxAgeMs=2"); w.Code != 409 || !strings.Contains(w.Body.String(), "EVIDENCE_FRAME_STALE") {
		t.Fatal("expired at send", w.Code)
	}
	s.counter = func() (int64, error) { return 0, errors.New("clock failed") }
	if w := local(s, "GET", path+"?fresh=1"); w.Code != 500 {
		t.Fatal("clock failure")
	}
	for range evidencestream.MaxSubscribers - 1 {
		attach(t, s)
	}
	if w := local(s, "POST", pullRoot+"?fps=5"); w.Code != 429 {
		t.Fatal("reader bound")
	}
	c.runs["evr_test"] = evidence.RunStatus{RunID: "evr_test", State: evidence.RunStopping}
	if w := local(s, "GET", path); w.Code != 409 {
		t.Fatal("stopped run")
	}
	if w := local(s, "POST", pullRoot+"?fps=5"); w.Code != 409 {
		t.Fatal("attached to draining run")
	}
}

func TestPullUsesBothAcquisitionAndCompositorClocks(t *testing.T) {
	s, c := newPullFixture(t)
	id := attach(t, s)
	path := pullRoot + "/" + id + "/frame"
	const barrier = 100000000
	// A capture already waiting inside WGC can return a later timestamp.
	// The inverse is possible when WGC already held an older frame.
	for i, pair := range [][2]int64{{barrier, barrier + 20}, {barrier + 1, barrier}, {barrier - 1, barrier + 1}} {
		publishTimed(c, uint64(i+1), pair[0], pair[1], 1)
		s.counter = func() (int64, error) { return barrier + 30, nil }
		if w := local(s, "GET", path+"?after100ns=100000000&waitMs=0"); w.Code != 204 || w.Header().Get("X-Evidence-After100ns") != "100000000" {
			t.Fatal("pre-barrier observation accepted", pair, w.Code)
		}
	}
	// On Windows the compositor stamp can lead the counter at selection
	// by a few milliseconds. Do not clamp the stamp or claim an early frame.
	const stamp = barrier + 24000
	publishTimed(c, 4, barrier+1, stamp, 1)
	reads := 0
	s.counter = func() (int64, error) {
		reads++
		if reads == 1 {
			return barrier + 10, nil
		}
		return stamp, nil
	}
	p := decode(t, local(s, "GET", path+"?after100ns=100000000&waitMs=500"), id, nil)
	if reads != 3 || p.CaptureStarted100ns != barrier+1 || p.Source.SystemRelativeTime != stamp || p.Selected != stamp {
		t.Fatal("advance to original timestamp failed", reads, p)
	}
	s.counter = func() (int64, error) { return barrier + 10, nil }
	for _, wait := range []string{"0", "1"} {
		publishTimed(c, 5, barrier+1, stamp, 1)
		if w := local(s, "GET", path+"?waitMs="+wait); w.Code != 204 {
			t.Fatal("early frame exceeded selection budget", w.Code)
		}
	}
	for _, pair := range [][2]int64{{0, barrier}, {barrier + 11, barrier}, {barrier, stamp}, {barrier, 1<<63 - 1}} {
		publishTimed(c, 6, pair[0], pair[1], 1)
		if w := local(s, "GET", path); w.Code != 500 || !strings.Contains(w.Body.String(), "EVIDENCE_STREAM_FAILED") {
			t.Fatal("invalid or stopped clock passed", pair, w.Code)
		}
	}
}

func waitPullCondition(t *testing.T, ready func() bool) {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for !ready() {
		if time.Now().After(until) {
			t.Fatal("reader state did not converge")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSingleOutstandingPullAndDetach(t *testing.T) {
	s, c := newPullFixture(t)
	id := attach(t, s)
	path := pullRoot + "/" + id
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pending := func() <-chan int {
		done := make(chan int, 1)
		go func() {
			req := httptest.NewRequest("GET", path+"/frame?waitMs=5000", nil).WithContext(ctx)
			req.Header.Set("Authorization", "Bearer "+testToken)
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, req)
			done <- w.Code
		}()
		waitPullCondition(t, func() bool { return len(s.readers.inflight) == 1 })
		return done
	}
	first := pending()
	if w := local(s, "GET", path+"/frame?waitMs=0"); w.Code != 409 || !strings.Contains(w.Body.String(), "EVIDENCE_READER_BUSY") {
		t.Fatal("concurrent request admitted")
	}
	cancel()
	select {
	case <-first:
	case <-time.After(time.Second):
		t.Fatal("cancelled pull did not return")
	}
	if w := local(s, "GET", path+"/frame?waitMs=0"); w.Code != 204 {
		t.Fatal("cancel consumed lease")
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	second := pending()
	if w := local(s, "DELETE", path); w.Code != 204 {
		t.Fatal(w.Code)
	}
	select {
	case code := <-second:
		if code != 409 {
			t.Fatal(code)
		}
	case <-time.After(time.Second):
		t.Fatal("detach did not unblock pull")
	}
	if c.hub.Stats().LiveReaders != 0 || len(s.readers.inflight) != 0 {
		t.Fatal("leaked capacity")
	}
}

func TestPullExpiryAndSharedStreamLimit(t *testing.T) {
	s, c := newPullFixture(t)
	stream, err := c.hub.Subscribe(7)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	for range evidencestream.MaxSubscribers - 1 {
		attach(t, s)
	}
	if w := local(s, "POST", pullRoot+"?fps=1"); w.Code != 429 {
		t.Fatal("separate capacity for pull and push")
	}
	c.hub.Close()
	waitPullCondition(t, func() bool { s.readers.mu.Lock(); defer s.readers.mu.Unlock(); return len(s.readers.entries) == 0 })

	s, c = newPullFixture(t)
	s.readers.idle = 25 * time.Millisecond
	id := attach(t, s)
	waitPullCondition(t, func() bool { return c.hub.Stats().LiveReaders == 0 })
	if w := local(s, "GET", pullRoot+"/"+id+"/frame"); w.Code != 404 || c.hub.Stats().LiveFPS != 0 {
		t.Fatal("idle demand survived")
	}
}

type slowPullWriter struct {
	*httptest.ResponseRecorder
	started chan struct{}
	resume  <-chan struct{}
}

func (w *slowPullWriter) Write(b []byte) (int, error) {
	if w.Body.Len() == 0 {
		close(w.started)
		<-w.resume
	}
	return w.ResponseRecorder.Write(b)
}

func TestPullDetachCannotBypassBlockedWriteLimit(t *testing.T) {
	s, c := newPullFixture(t)
	var ids []string
	for range evidencestream.MaxSubscribers {
		ids = append(ids, attach(t, s))
	}
	publishNative(c, 1, 99999999, 1)
	resume := make(chan struct{})
	defer func() {
		if resume != nil {
			close(resume)
		}
	}()
	var writers []*slowPullWriter
	done := make(chan struct{}, len(ids))
	for _, id := range ids {
		w := &slowPullWriter{httptest.NewRecorder(), make(chan struct{}), resume}
		writers = append(writers, w)
		go func() {
			r := httptest.NewRequest("GET", pullRoot+"/"+id+"/frame", nil)
			r.Header.Set("Authorization", "Bearer "+testToken)
			s.Handler().ServeHTTP(w, r)
			done <- struct{}{}
		}()
	}
	for i, w := range writers {
		select {
		case <-w.started:
		case <-time.After(3 * time.Second):
			t.Fatal("pull never began writing")
		}
		path := pullRoot + "/" + ids[i]
		if local(s, "GET", path+"/frame?waitMs=0").Code != 409 || local(s, "DELETE", path).Code != 204 {
			t.Fatal("writer did not own its lease until detach")
		}
	}
	id := attach(t, s)
	path := pullRoot + "/" + id + "/frame?waitMs=0"
	publishNative(c, 2, 100000000, 2)
	if w := local(s, "GET", path); w.Code != 429 {
		t.Fatal("detaching allowed unbounded extra in-flight writes", w.Code)
	}
	close(resume)
	resume = nil
	for range writers {
		<-done
	}
	for i, w := range writers {
		if h := decode(t, w.ResponseRecorder, ids[i], nil); h.Sequence != 1 {
			t.Fatal("in-flight pixels were replaced")
		}
	}
	if h := decode(t, local(s, "GET", path), id, nil); h.Sequence != 2 || h.Source.Epoch != 2 {
		t.Fatal("busy response lost the unconsumed sample")
	}
}

func TestStreamFailureCorrelatesOnlyFailingPacket(t *testing.T) {
	s, c := newPullFixture(t)
	var logs bytes.Buffer
	s.logger = slog.New(slog.NewJSONHandler(&logs, nil))
	id := attach(t, s)
	path := pullRoot + "/" + id + "/frame"
	publishNative(c, 41, 90000000, 1)
	decode(t, local(s, "GET", path), id, nil)
	c.hub.Publish(videocapture.Tick{At: time.Now().UTC(), FPS: 15, Live: true}, videocapture.Sample{Stage: "wgc_frame", Err: errors.New("unrelated gap")})
	if h := decode(t, local(s, "GET", path), id, nil); h.Kind != "gap" {
		t.Fatal(h)
	}
	if w := local(s, "GET", path+"?waitMs=0"); w.Code != 204 || logs.Len() != 0 {
		t.Fatal(w.Code, logs.String())
	}

	publishTimed(c, 42, 99999999, 100000100, 1)
	w := local(s, "GET", path+"?after100ns=123&waitMs=500")
	var record struct {
		DiagnosticID, RunID, ReaderID, Stage, Error, Msg                             string
		Sequence, CaptureStarted100ns, SystemRelative100ns, Counter100ns, After100ns int64
	}
	if err := json.Unmarshal(logs.Bytes(), &record); err != nil {
		t.Fatal(err, logs.String())
	}
	if w.Code != 500 || record.Msg != "EVIDENCE_STREAM_FAILED" || len(record.DiagnosticID) != 32 || w.Header().Get("X-Evidence-Diagnostic-Id") != record.DiagnosticID ||
		record.RunID != "evr_test" || record.ReaderID != id || record.Stage != "compositor_wait" || record.Sequence != 42 || record.CaptureStarted100ns != 99999999 || record.SystemRelative100ns != 100000100 || record.Counter100ns != 100000000 || record.After100ns != 123 ||
		record.Error != "Evidence clock did not reach the compositor time" {
		t.Fatal(w.Code, logs.String())
	}
	for _, private := range []string{testToken, "Test.exe", "unrelated gap", "waitMs="} {
		if strings.Contains(logs.String(), private) {
			t.Fatal("unexpected private context")
		}
	}
	previous := record.DiagnosticID
	logs.Reset()
	s.counter = func() (int64, error) { return 0, errors.New("counter unavailable") }
	w = local(s, "GET", path+"?fresh=1")
	if w.Code != 500 || json.Unmarshal(logs.Bytes(), &record) != nil || record.Stage != "fresh_clock" || record.Sequence != 0 || record.Error != "counter unavailable" || record.DiagnosticID == previous {
		t.Fatal(w.Code, logs.String())
	}
}
