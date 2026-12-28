//go:build windows && amd64

package runtimeacceptance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/frametap"
	"github.com/qoli/WindowsAgent/internal/videocapture"
	"github.com/qoli/WindowsAgent/internal/visuallog"
)

// Use synthetic pixels, an isolated journal and an unavailable model. No
// installed service, desktop capture, inference host or task is touched.
func TestPassiveVisualLogSurvivesModelOutage(t *testing.T) {
	f := newFixture(t, "windows-visual-log.exe")
	f.startEvents(t, "256", "0")
	tap := fmt.Sprintf("Local\\WindowsAgent.Evidence.Test%d.v1", os.Getpid())
	publisher, err := frametap.CreatePublisher(tap)
	requireOK(t, err)
	defer publisher.Close()
	f.prepareObservation(t, "Fixture.exe", tap)
	var calls atomic.Int32
	var available atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected model request %s %s", r.Method, r.URL.Path)
		}
		calls.Add(1)
		if !available.Load() {
			http.Error(w, "model offline", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"description\":\"Synthetic fixture frame.\"}"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()
	process, addr := f.launchVisualLog(t, "Fixture.exe", server.URL)
	token, err := os.ReadFile(f.token)
	requireOK(t, err)
	status := func() visuallog.Status {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/v1/visual-log/status", nil)
		requireOK(t, err)
		req.Header.Set("Authorization", "Bearer "+string(token))
		res, err := f.http.Do(req)
		requireOK(t, err)
		defer res.Body.Close()
		var s visuallog.Status
		requireOK(t, json.NewDecoder(res.Body).Decode(&s))
		return s
	}
	initial := status()
	if initial.State != "warming" || initial.SessionID == "" || calls.Load() != 0 {
		t.Fatalf("idle: %+v calls=%d", initial, calls.Load())
	}
	base := time.Now().UTC().Truncate(time.Second).Add(-4 * time.Second)
	publish := func(n uint64, age time.Duration) {
		t.Helper()
		requireOK(t, publisher.Publish(context.Background(), videocapture.Frame{
			ScheduledAt: base.Add(time.Duration(n) * time.Second), ObservedAt: time.Now().UTC().Add(-age), Sequence: n,
			ForegroundExecutable: "Fixture.exe", Width: frametap.Width, Height: frametap.Height,
			PixelFormat: videocapture.PixelFormatBGRX32BottomUp, Pixels: make([]byte, frametap.PixelBytes)}))
	}
	waitFor := func(drops, last uint64) {
		t.Helper()
		var got visuallog.Status
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			got = status()
			if got.SessionID != initial.SessionID {
				t.Fatal("producer restarted")
			}
			if got.State == "active" && got.DroppedSamples == drops && got.LastSequence == last {
				return
			}
			time.Sleep(60 * time.Millisecond)
		}
		t.Fatalf("want drops=%d last=%d, got %+v", drops, last, got)
	}
	publish(1, 0)
	waitFor(1, 0) // failed warmup remains non-terminal
	publish(2, 0)
	waitFor(2, 0)
	f.ready(t, process, addr)
	publish(3, time.Minute)
	waitFor(3, 0)
	time.Sleep(600 * time.Millisecond)
	if status().DroppedSamples != 3 || calls.Load() != 2 {
		t.Fatal("idle or stale tap caused a repeated attempt")
	}
	available.Store(true)
	publish(4, 0)
	waitFor(3, 2)
	events, _, _, err := f.client.Replay(context.Background(), 0, 10)
	requireOK(t, err)
	if len(events) != 2 || events[0].Type != "visual-log.failure" || events[1].Type != "visual-log.observation" ||
		events[0].SessionID != initial.SessionID || events[1].SessionID != initial.SessionID || calls.Load() != 3 {
		t.Fatalf("unexpected events=%d attempts=%d", len(events), calls.Load())
	}
	t.Log("idle startup made zero calls; failed warmup and sample kept health; stale frame counted once; fresh frame recovered in same session")
}

func (f *fixture) prepareObservation(t *testing.T, rule, tap string) {
	t.Helper()
	root := filepath.Join(f.root, "source", rule)
	write(t, filepath.Join(root, "rule.json"), descriptor)
	write(t, filepath.Join(root, "Evidence", "config.json"), fmt.Sprintf(`{
 "schemaVersion":3,"moduleId":"fixture/evidence","kind":"evidence-recorder","runtime":"wgc-evidence-video-v1","targetExecutable":%q,
 "recording":{"width":1920,"height":1080,"framesPerSecond":1,"segmentSeconds":10,"codec":"h264","container":"mp4","bitrate":2000000,"includeCursor":false},
 "frameTap":{"name":%q},"maxRangeSeconds":60}`, rule, tap))
	write(t, filepath.Join(root, "VisualLog", "config.json"), fmt.Sprintf(`{
 "schemaVersion":2,"moduleId":"fixture/log","kind":"visual-log","runtime":"omlx-visual-log-v2","targetExecutable":%q,
 "intervalMs":250,"warmupCalls":1,"evidence":{"frameTapName":%q,"maxFrameAgeMs":3000,"warmupFrameTimeoutMs":5000},
 "prompt":"Describe the image.","model":{"id":"fixture","maxTokens":64,"temperature":1.0,"topP":0.95,"topK":64},
 "output":{"stream":"visual-log","observationType":"visual-log.observation","failureType":"visual-log.failure","descriptionMinWords":1,"descriptionMaxWords":16}}`, rule, tap))
	f.publishRule(t, rule)
}

func (f *fixture) launchVisualLog(t *testing.T, rule, modelURL string) (*process, string) {
	t.Helper()
	addr := loopback(t)
	process := f.launch(t, "windows-visual-log.exe",
		"--config", filepath.Join(f.root, "Rules", "active.json"), "--rule-id", rule,
		"--model-base-url", modelURL+"/v1", "--model-api-key-file", f.token,
		"--event-base-url", "http://"+f.events, "--event-token-file", f.token,
		"--status-listen", addr, "--status-token-file", f.token,
		"--log-file", filepath.Join(f.root, "log.jsonl"), "--status-file", filepath.Join(f.root, "producer.json"))
	f.ready(t, process, addr)
	return process, addr
}
