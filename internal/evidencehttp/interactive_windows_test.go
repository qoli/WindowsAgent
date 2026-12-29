//go:build windows && amd64

package evidencehttp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidence"
	"github.com/qoli/WindowsAgent/internal/evidencestream"
	"github.com/qoli/WindowsAgent/internal/frametap"
	"github.com/qoli/WindowsAgent/internal/mfvideo"
	"github.com/qoli/WindowsAgent/internal/recordingindicator"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/videocapture"
	"github.com/qoli/WindowsAgent/internal/visuallog"
	"github.com/qoli/WindowsAgent/internal/wgc"
	"golang.org/x/sys/windows"
)

var interactiveRules = flag.String("interactive-evidence-rules", "", "installed Rules root for an isolated signed-in WGC test")
var recordingFPS = flag.Int("interactive-recording-fps", 5, "Evidence recording rate for the signed-in test (0 uses config)")
var interactiveFPS = flag.Int("interactive-evidence-fps", 15, "Evidence native subscription rate for the signed-in test")

func TestInteractiveEvidenceStream(t *testing.T) {
	if *interactiveRules == "" {
		t.Skip("set -interactive-evidence-rules to opt into a finite screen recording")
	}
	var session uint32
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(windows.ProcessIdToSessionId(uint32(os.Getpid()), &session))
	if session == 0 {
		t.Fatal("signed-in session required")
	}
	installed, err := rules.OpenInstalled(*interactiveRules)
	must(err)
	cfg := testConfig()
	cfg.FrameTap.Name = fmt.Sprintf("Local\\WindowsAgent.Evidence.Isolated%d.v1", os.Getpid())
	publisher, err := frametap.CreatePublisher(cfg.FrameTap.Name)
	must(err)
	defer publisher.Close()
	reader, err := frametap.OpenSlotReader(cfg.FrameTap.Name)
	must(err)
	defer reader.Close()
	indexReader, err := frametap.OpenReader(cfg.FrameTap.Name)
	must(err)
	defer indexReader.Close()
	index, err := visuallog.NewFrameTapSource(indexReader, 3*time.Second)
	must(err)
	w, err := wgc.New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	must(err)
	defer func() { must(w.CloseVideo()) }()
	root := t.TempDir()
	factory := evidence.EncoderFactoryFunc(func(path string, format evidence.VideoFormat) (evidence.SegmentEncoder, error) {
		return mfvideo.NewEncoder(path, mfvideo.Format(format))
	})
	store, err := evidence.OpenStore(root, cfg, factory)
	must(err)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	recorder := evidence.Recorder{Stream: w, Config: cfg, FrameTap: publisher, Lifecycle: recordingindicator.NewPublisher(), Sink: store,
		ResolveRule: func(exe string) (evidence.RuleBinding, error) {
			r, err := installed.Resolve(exe)
			return evidence.RuleBinding{Status: r.Status, ID: r.ID, Generation: r.Generation}, err
		}}
	controller, err := evidence.NewRunController(ctx, recorder)
	must(err)
	defer controller.Close()
	var b [32]byte
	_, err = rand.Read(b[:])
	must(err)
	token := hex.EncodeToString(b[:])
	api, err := New(store, mfvideo.NewDecoder(), token, time.Minute, controller)
	must(err)
	server := httptest.NewServer(api.Handler())
	defer server.Close()
	call := func(path, body string, code int) *http.Response {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req, err := http.NewRequestWithContext(ctx, method, server.URL+"/v1/evidence/"+path, strings.NewReader(body))
		must(err)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := server.Client().Do(req)
		must(err)
		if resp.StatusCode != code {
			resp.Body.Close()
			t.Fatal(path, resp.Status)
		}
		return resp
	}
	read := func(resp *http.Response, to any) {
		t.Helper()
		defer resp.Body.Close()
		must(json.NewDecoder(resp.Body).Decode(to))
	}
	var status evidence.RunStatus
	body := `{"durationSeconds":8,"historyFps":3,"historySeconds":2}`
	if *recordingFPS != 0 {
		body = fmt.Sprintf(`{"durationSeconds":8,"recordingFps":%d,"historyFps":3,"historySeconds":2}`, *recordingFPS)
	}
	read(call("runs", body, 202), &status)
	fps := status.RecordingFPS
	if fps != max(*recordingFPS, 1) {
		t.Fatal("recording rate", fps)
	}
	id := status.RunID
	path := "runs/" + id
	wait := func(state string) {
		t.Helper()
		for status.State != state {
			if status.State == evidence.RunFailed || status.State == evidence.RunCompleted {
				t.Fatal(status.State, status.LastError)
			}
			time.Sleep(50 * time.Millisecond)
			read(call(path, "", 200), &status)
		}
	}
	wait(evidence.RunRecording)
	var barrier struct {
		After int64 `json:"after100ns"`
	}
	live := call(fmt.Sprintf("%s/stream?fps=%d", path, *interactiveFPS), "", 200)
	defer live.Body.Close()
	read(call(path+"/barrier", "", 200), &barrier)
	var first, last evidencestream.Packet
	var ages []float64
	metrics := map[string][]float64{}
	add := func(name string, v float64) { metrics[name] = append(metrics[name], v) }
	var gaps int
	var replaced uint64
	for {
		p := readPacket(t, live.Body, id)
		replaced += p.Replaced
		if p.Kind == "end" {
			break
		}
		if p.Kind == "gap" {
			gaps++
			if gaps == 1 {
				t.Log("first live gap", p.Stage, p.Error)
			}
			continue
		}
		if p.Source == nil || p.Width != p.Source.Width || p.Height != p.Source.Height || p.Source.Epoch == 0 || p.Source.PID == 0 || p.Source.RuleStatus == "" || p.ForegroundPath == "" || p.Source.RuleError != "" || p.Sequence <= last.Sequence {
			t.Fatal("missing or invalid native observation provenance")
		}
		if p.CaptureStarted100ns <= barrier.After || p.Source.SystemRelativeTime <= barrier.After {
			continue
		}
		if last.Source != nil && p.Source.SystemRelativeTime <= last.Source.SystemRelativeTime {
			t.Fatal("non advancing compositor stamp")
		}
		now, err := videocapture.Counter100ns()
		must(err)
		age := float64(now-p.Source.SystemRelativeTime) / 10000
		if age < 0 {
			t.Fatal("invalid QPC relation", age)
		}
		received := time.Now().UTC()
		src := p.Source
		add("dispatch", float64(src.DispatchUs)/1000)
		add("scaledMap", float64(src.ScaleMapUs)/1000)
		add("nativeMap", float64(src.NativeMapUs)/1000)
		add("wait", float64(src.WaitUs)/1000)
		add("readback", float64(src.ReadbackUs)/1000)
		add("convert", float64(src.ConvertUs)/1000)
		add("rule", float64(src.RuleUs)/1000)
		add("server", float64(src.ReadyAt.Sub(src.StartedAt).Microseconds())/1000)
		add("delivery", float64(received.Sub(src.ReadyAt).Microseconds())/1000)
		add("ageAtStart", age-float64(received.Sub(src.StartedAt).Microseconds())/1000)
		ages = append(ages, age)
		p.Pixels = nil
		if first.Source == nil {
			first = p
		}
		last = p
		if p.ScheduledAt.Sub(first.ScheduledAt) >= 3*time.Second {
			break
		}
	}
	live.Body.Close()
	if len(ages) < 3 {
		t.Fatal("insufficient post-barrier observations", len(ages), gaps)
	}
	sort.Float64s(ages)
	t.Logf("session=%d runtime=%s foreground=%s rule=%s run=%s native=%dx%d liveFPS=%d frames=%d gaps=%d replaced=%d span=%v loopbackAgeMS p50=%.2f p95=%.2f", session, evidence.RuntimeID, first.ForegroundExecutable, first.Source.RuleStatus, id, first.Width, first.Height, *interactiveFPS, len(ages), gaps, replaced, last.ScheduledAt.Sub(first.ScheduledAt), ages[len(ages)/2], ages[len(ages)*95/100])
	for k, x := range metrics {
		sort.Float64s(x)
		t.Logf("%s ms p50=%.2f p95=%.2f", k, x[len(x)/2], x[len(x)*95/100])
	}
	low := false
	for status.State == evidence.RunRecording {
		time.Sleep(100 * time.Millisecond)
		read(call(path, "", 200), &status)
		if status.LiveReaders == 0 && status.CaptureFPS == max(fps, 3) {
			low = true
		}
	}
	wait(evidence.RunCompleted)
	t.Logf("recordingFPS=%d capture=%d gaps=%d recorded=%d gaps=%d delayed=%d events=%d gaps=%d tapFailures=%d lastError=%s", fps, status.CaptureFrames, status.CaptureGaps, status.Frames, status.Gaps, status.DelayedFrames, status.EventFrames, status.EventGaps, status.TapFailures, status.LastError)
	if !low || status.EventSyncHz != 1 || status.EventFrames < 2 || (fps > 1 && status.Frames <= status.EventFrames) || (fps == 1 && status.Frames != status.EventFrames) || status.TapFailures != 0 || status.LiveReaders != 0 || (*interactiveFPS > fps && status.CaptureFrames <= status.Frames) {
		t.Fatal("rate isolation failed")
	}
	slot, err := reader.LatestSlot(ctx, time.Time{})
	must(err)
	indexFrame, err := index.Latest(ctx, time.Time{})
	must(err)
	if slot.ScheduledAt.Nanosecond() != 0 || !indexFrame.ScheduledAt.Equal(slot.ScheduledAt) ||
		indexFrame.ForegroundRevision != slot.Sequence || !indexFrame.ObservedAt.Equal(slot.ObservedAt) ||
		indexFrame.ContentType != "image/jpeg" || len(indexFrame.Content) == 0 {
		t.Fatal("Reaction and Visual Log read different evidence")
	}
	history := call(path+"/history", "", 200)
	defer history.Body.Close()
	var count int
	for {
		p := readPacket(t, history.Body, id)
		if p.Kind == "end" {
			break
		}
		if p.Kind == "frame" && (p.Width != 1920 || p.Height != 1080) {
			t.Fatal("unexpected history format")
		}
		count++
	}
	if count != 6 {
		t.Fatal("history ring slots", count)
	}
	reopened, err := evidence.OpenStore(root, cfg, factory)
	must(err)
	archive, err := reopened.CreateArchive(ctx, status.RequestedAt.UTC(), status.EndsAt.UTC())
	must(err)
	if archive.Manifest.FrameCount != int(status.Frames) || archive.Manifest.GapCount != int(status.Gaps) {
		t.Fatal("archive coverage mismatch")
	}
	var matched bool
	var start time.Time
	var events uint64
	for _, seg := range archive.Manifest.Segments {
		if seg.RunID != id || seg.FramesPerSecond != fps {
			t.Fatal("wrong committed segment")
		}
		for _, r := range seg.Records {
			if r.Kind != "frame" {
				continue
			}
			if r.EventAt != nil {
				events++
				if r.EventAt.Equal(slot.ScheduledAt) && r.Sequence == slot.Sequence && r.ObservedAt.Equal(slot.ObservedAt) {
					matched = true
				}
			}
			if r.ScheduledAt.Nanosecond() == 0 && start.IsZero() {
				start = r.ScheduledAt
			}
		}
	}
	if !matched || events != status.EventFrames || events+status.EventGaps != (status.Frames+status.Gaps+uint64(fps)-1)/uint64(fps) {
		t.Fatal("tap does not match recording timeline", events)
	}
	sheet, err := reopened.CreateContactSheet(ctx, evidence.ContactSheetSpec{From: start, Columns: 2, Rows: 1, IntervalSeconds: 1}, mfvideo.NewDecoder())
	must(err)
	if len(sheet.Content) == 0 {
		t.Fatal("no decoded evidence")
	}
	t.Logf("segments=%d latestTapSequence=%d historySlots=%d contactCells=%d", len(archive.Manifest.Segments), slot.Sequence, count, sheet.CellCount)
}
