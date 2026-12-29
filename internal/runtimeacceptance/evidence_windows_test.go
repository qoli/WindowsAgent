//go:build windows && amd64

package runtimeacceptance

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidence"
	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencestream"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/reactionaction"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/visuallog"
	"golang.org/x/sys/windows"
)

var interactiveEvidence = flag.Bool("interactive-evidence", false, "opt into isolated WGC, Evidence and Visual Log process acceptance")

// Launch the GUI binaries with an isolated Rule, journal, model stub and
// loopback listeners. Exercise only the read side of Reaction Actions.
func TestInteractiveEvidenceReaders(t *testing.T) {
	if !*interactiveEvidence {
		t.Skip("requires -interactive-evidence and -interactive-foreground")
	}
	var session uint32
	requireOK(t, windows.ProcessIdToSessionId(uint32(os.Getpid()), &session))
	fg, err := foreground.Snapshot()
	requireOK(t, err)
	if session == 0 || !strings.EqualFold(fg.ExecutableName, *foregroundEXE) {
		t.Fatal("signed-in session and specified foreground required")
	}
	f := newFixture(t, "windows-evidence-recorder.exe", "windows-visual-log.exe")
	f.startEvents(t, "256", "0")
	id := fg.ExecutableName
	f.prepareObservation(t, id, fmt.Sprintf("Local\\WindowsAgent.Evidence.Isolated%d.v1", os.Getpid()))
	key, err := os.ReadFile(f.token)
	requireOK(t, err)
	for _, name := range []string{"evidence.token", "visual-log-control.token"} {
		write(t, filepath.Join(f.root, name), string(key))
	}
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" {
			t.Error("unexpected model request")
			return
		}
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			return
		}
		calls.Add(1)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"description\":\"Synthetic fixture frame.\"}"},"finish_reason":"stop"}]}`)
	}))
	defer model.Close()
	root := filepath.Join(f.root, "Rules")
	addr := loopback(t)
	recorder := f.launch(t, "windows-evidence-recorder.exe",
		"--config", filepath.Join(root, rules.ActiveFile), "--rule-id", id,
		"--data-dir", filepath.Join(f.root, "recordings"), "--listen", addr, "--token-file", f.token)
	f.ready(t, recorder, addr)
	// Visual Log opens the recorder's mapping even while acquisition is idle.
	_, visual := f.launchVisualLog(t, id, model.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 22*time.Second)
	defer cancel()
	request := func(method, url, body string, code int, dest any) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, "http://"+url, strings.NewReader(body))
		requireOK(t, err)
		req.Header.Set("Authorization", "Bearer "+string(key))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := f.http.Do(req)
		requireOK(t, err)
		if res.StatusCode != code {
			res.Body.Close()
			t.Fatalf("unexpected %s status %d", req.URL.Path, res.StatusCode)
		}
		if dest != nil {
			defer res.Body.Close()
			requireOK(t, json.NewDecoder(res.Body).Decode(dest))
		}
		return res
	}
	runs := addr + "/v1/evidence/runs"
	var status evidence.RunStatus
	request("POST", runs, `{"durationSeconds":20,"recordingFps":5}`, 202, &status)
	run := runs + "/" + status.RunID
	refresh := func() {
		t.Helper()
		request("GET", run, "", 200, &status)
		if status.State == evidence.RunFailed {
			t.Fatal("candidate recorder failed", status.LastError)
		}
	}
	for status.State == evidence.RunStarting {
		time.Sleep(50 * time.Millisecond)
		refresh()
	}
	if status.State != evidence.RunRecording || status.EventSyncHz != 1 || status.RecordingFPS != 5 {
		t.Fatal("unexpected run state or rates", status.State)
	}
	live := request("GET", run+"/stream?fps=10", "", 200, nil)
	defer live.Body.Close()
	if live.Header.Get("Content-Type") != evidencestream.ContentType {
		t.Fatal("wrong Evidence stream version")
	}
	var log visuallog.Status
	var native int
	var lastStamp int64
	read := func() string {
		t.Helper()
		p, err := evidencestream.ReadPacket(live.Body, status.RunID)
		requireOK(t, err)
		if p.Kind == "frame" {
			if p.Source.SystemRelativeTime <= lastStamp || p.Source.RuleStatus != rules.StatusMatched ||
				p.Source.RuleID != id || p.Source.Generation == "" || p.Source.PID != fg.ProcessID ||
				p.Width != p.Source.Width || p.Height != p.Source.Height {
				t.Fatal("live frame binding mismatch")
			}
			lastStamp = p.Source.SystemRelativeTime
			native++
		}
		return p.Kind
	}
	for status.EventFrames < 2 || log.State != visuallog.StateActive || log.LastSequence == 0 {
		if read() == "end" {
			t.Fatal("acquisition ended before Visual Log received the tap")
		}
		refresh()
		request("GET", visual+"/v1/visual-log/status", "", 200, &log)
	}
	src, err := reactionaction.NewLocalSource(f.root, root, "http://"+addr, "http://"+visual)
	requireOK(t, err)
	watch, err := src.Open(ctx, id)
	requireOK(t, err)
	defer watch.Close()
	if binding := watch.Identity(); binding.EvidenceRunID != status.RunID || binding.VisualLogSessionID != log.SessionID {
		t.Fatal("Reaction bound to a different run or index")
	}
	first, err := watch.Next(ctx, *status.StartedAt)
	requireOK(t, err)
	next, err := watch.Next(ctx, first.ScheduledAt)
	requireOK(t, err)
	if first.ScheduledAt.Nanosecond() != 0 || next.ScheduledAt.Nanosecond() != 0 ||
		next.ScheduledAt.Sub(first.ScheduledAt) < time.Second || next.Sequence <= first.Sequence {
		t.Fatal("Reaction lost its whole-second cursor")
	}
	var reader struct {
		ReaderID string
		Protocol string
	}
	request("POST", run+"/readers?fps=15", "", 201, &reader)
	if reader.Protocol != "windows-evidence-pull-v1" || reader.ReaderID == "" {
		t.Fatal("missing pull reader binding")
	}
	path := run + "/readers/" + reader.ReaderID
	var previous evidencepull.Header
	var barrier int64
	for i := 0; i < 3; {
		query := fmt.Sprintf("?afterSequence=%d", previous.Sequence)
		if barrier == 0 {
			query += "&fresh=1"
		} else {
			query += fmt.Sprintf("&after100ns=%d", barrier)
		}
		if previous.SHA256 != "" {
			query += "&knownSha256=" + previous.SHA256
		}
		res := request("GET", path+"/frame"+query, "", 200, nil)
		frame, err := evidencepull.Read(res.Body, status.RunID, reader.ReaderID, previous.Pixels)
		res.Body.Close()
		requireOK(t, err)
		if frame.After <= 0 || barrier != 0 && frame.After != barrier {
			t.Fatal("wrong post-receipt threshold")
		}
		if frame.Kind == "gap" {
			barrier = frame.After
			continue
		}
		if frame.Source.PID != fg.ProcessID || frame.Source.RuleID != id || frame.Source.Generation == "" ||
			frame.CaptureStarted100ns <= frame.After || frame.Source.SystemRelativeTime <= frame.After || frame.Sequence <= previous.Sequence {
			t.Fatal("pull lost provenance or returned pre-barrier pixels")
		}
		t.Logf("pull=%s native=%dx%d seq=%d replaced=%d discarded=%d encoding=%s bytes=%d ageAtEncodeMS=%.2f",
			reader.Protocol, frame.Width, frame.Height, frame.Sequence, frame.Replaced, frame.Discarded,
			frame.Encoding, frame.Bytes, float64(frame.Ready-frame.Source.SystemRelativeTime)/10000)
		previous = frame
		barrier = 0
		i++
	}
	request("DELETE", path, "", 204, nil).Body.Close()
	refresh()
	if status.State != evidence.RunRecording || status.LiveReaders != 1 || status.LiveFPS != 10 ||
		status.RecordingFPS != 5 || status.EventSyncHz != 1 || watch.Check(ctx) != nil {
		t.Fatal("pull reader detached another consumer or changed the run")
	}
	request("POST", run+"/stop", "", 202, &status)
	for read() != "end" {
	}
	for status.State == evidence.RunStopping {
		time.Sleep(50 * time.Millisecond)
		refresh()
	}
	if status.State != evidence.RunCompleted || status.StopRequestedAt == nil || status.Frames <= status.EventFrames ||
		status.EventFrames < 3 || status.TapFailures != 0 || status.LiveReaders != 0 || native < 3 ||
		watch.Check(ctx) == nil || calls.Load() == 0 {
		t.Fatal("inconsistent reader lifecycle", status.State, status.Frames, status.EventFrames, native, calls.Load())
	}
	request("GET", run+"/stream?fps=10", "", 409, &struct{}{})
	request("GET", path+"/frame", "", 409, &struct{}{})
	t.Logf("session=%d foreground=%s runtime=%s run=%s state=%s native=%d recorded=%d gaps=%d events=%d eventGaps=%d visualLog=%s reactionSlots=%d,%d",
		session, id, evidence.RuntimeID, status.RunID, status.State, native, status.Frames, status.Gaps, status.EventFrames, status.EventGaps, log.State, first.Sequence, next.Sequence)
}
