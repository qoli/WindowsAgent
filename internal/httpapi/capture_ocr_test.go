package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/artifact"
	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/captureocr"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/ocrworker"
	"github.com/qoli/WindowsAgent/internal/rules"
)

const (
	testDetector   = "ppocrv6-small-det-onnx-official"
	testRecognizer = "ppocrv6-small-rec-onnx-official-w480"
)

// This test Rule declares workers but has no Actions, including OCR Actions.
func ocrTestServer(t *testing.T) *Server {
	t.Helper()
	s, _ := newTestServer(t, &fakeCapturer{captureErr: errors.New("unexpected recapture")})
	dir := filepath.Join(s.rules.Root(), "game.exe")
	if err := os.Remove(filepath.Join(dir, rules.AgentsFilename)); err != nil {
		t.Fatal(err)
	}
	desc := `{"schemaVersion":7,"description":"Capture OCR test","runtimeProfiles":{
	"ocr/text-regions":{"runtime":"ppocr-onnx-dml-text-regions-worker-v1","residency":"while-rule-active","artifactId":"` + testDetector + `"},
	"ocr/w480":{"runtime":"ppocr-onnx-dml-worker-v1","residency":"while-rule-active","artifactId":"` + testRecognizer + `"}},
	"actions":{},"registrations":{},"ephemeralActionSequence":{"allowedActions":[]}}`
	if err := os.WriteFile(filepath.Join(dir, rules.RuleFilename), []byte(desc), 0600); err != nil {
		t.Fatal(err)
	}
	installFixtureDir(t, s, "game.exe")
	return s
}

func commitOCRFixture(t *testing.T, s *Server, data []byte) *artifact.Metadata {
	t.Helper()
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	in := testResult()
	in.Foreground.ObservedAt = time.Now().UTC()
	in.Rule, err = s.rules.ResolveCapture(context.Background(), in.Foreground.ExecutableName)
	if err != nil {
		t.Fatal(err)
	}
	in.Content, in.Profile, in.Format, in.ContentType, in.FileExtension = data, capture.ProfileNativePNG, "png", "image/png", ".png"
	in.Width, in.Height, in.Monitor.Width, in.Monitor.Height = cfg.Width, cfg.Height, cfg.Width, cfg.Height
	in.Quality, in.ChromaSubsampling = 0, ""
	meta, err := s.store.Commit(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return meta
}

func ocrInput(m *artifact.Metadata, profile string, b capture.PixelRegion) captureocr.Request {
	return captureocr.Request{ExpectedRule: rules.Identity{ID: m.Rule.ID, Generation: m.Rule.Generation}, ExpectedProcessID: m.Foreground.ProcessID, SHA256: m.SHA256, RuntimeProfile: profile, Region: b}
}

func ocrBody(t *testing.T, in captureocr.Request) string {
	t.Helper()
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

type fakeOCR struct {
	calls    []ocrworker.Request
	after    func()
	corrupt  func(*ocrworker.Evidence)
	provider string
	err      error
}

func (f *fakeOCR) proof(in ocrworker.Request) ocrworker.Evidence {
	f.calls = append(f.calls, in)
	ev := ocrworker.Evidence{ArtifactID: in.ArtifactID, CapturedAt: in.CapturedAt, Width: in.Width, Height: in.Height, RGBSHA256: fmt.Sprintf("%x", sha256.Sum256(in.RGB))}
	if f.corrupt != nil {
		f.corrupt(&ev)
	}
	if f.after != nil {
		f.after()
	}
	return ev
}
func (f *fakeOCR) DetectTextRegions(_ context.Context, rule, profile string, in ocrworker.Request) (ocrworker.TextRegionsResult, error) {
	if rule != "game.exe" || profile != "ocr/text-regions" {
		return ocrworker.TextRegionsResult{}, errors.New("wrong selection")
	}
	return ocrworker.TextRegionsResult{RequestID: in.RequestID, Evidence: f.proof(in), Models: ocrworker.TextRegionsModels{Provider: f.provider, DetectionArtifactID: testDetector, RecognitionArtifactID: testRecognizer, DetectionInputWidth: 1280, RecognitionInputWidth: 480, RecognitionInputHeight: 48}, Regions: []ocrworker.TextRegion{}}, f.err
}
func (f *fakeOCR) Recognize(_ context.Context, rule, profile string, in ocrworker.Request) (ocrworker.Result, error) {
	if rule != "game.exe" || profile != "ocr/w480" {
		return ocrworker.Result{}, errors.New("wrong selection")
	}
	return ocrworker.Result{RequestID: in.RequestID, Evidence: f.proof(in), Model: ocrworker.Model{Provider: f.provider, ArtifactID: testRecognizer, InputWidth: 480, InputHeight: 48}, Text: "sample", Confidence: 0.99}, f.err
}

func ocrFixture(t *testing.T) (*Server, *artifact.Metadata, *fakeOCR, *foreground.Info) {
	t.Helper()
	s := ocrTestServer(t)
	im := image.NewNRGBA(image.Rect(0, 0, 8, 6))
	im.SetNRGBA(2, 3, color.NRGBA{R: 1, G: 2, B: 3, A: 255})
	im.SetNRGBA(3, 3, color.NRGBA{R: 4, G: 5, B: 6, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	meta := commitOCRFixture(t, s, buf.Bytes())
	worker := &fakeOCR{provider: "DirectML"}
	fg := meta.Foreground
	s.ocr = captureocr.New(s.store, s.rules, worker, func() (foreground.Info, error) { return fg, nil })
	t.Cleanup(func() {
		if err := s.ocr.Close(); err != nil {
			t.Error(err)
		}
	})
	return s, meta, worker, &fg
}

func TestCaptureOCRUsesCommittedFrameAndRuleProfiles(t *testing.T) {
	s, m, f, _ := ocrFixture(t)
	path := "/v1/captures/" + m.ID + "/ocr"
	for i, profile := range []string{"ocr/text-regions", "ocr/w480"} {
		in := ocrInput(m, profile, capture.PixelRegion{Left: 2, Top: 3, Width: 2, Height: 2 - i})
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(ocrBody(t, in))))
		var got captureocr.Result
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.CaptureID != m.ID || got.Rule != in.ExpectedRule || got.ProcessID != in.ExpectedProcessID || got.SHA256 != m.SHA256 || got.Region != in.Region || got.RuntimeProfile != profile || (got.Detection != nil) != (i == 0) || (got.Line != nil) != (i == 1) {
			t.Fatalf("HTTP %d %s", w.Code, w.Body.String())
		}
		if len(f.calls) != i+1 {
			t.Fatal("wrong worker call count")
		}
		work := f.calls[i]
		if work.RequestID != w.Header().Get("X-Request-ID") || work.Snapshot == nil || work.CharacterConstraint != ocrworker.CharacterConstraintNone ||
			work.Width != 2 || work.Height != 2-i || !work.CapturedAt.Equal(m.CreatedAt.Truncate(time.Microsecond)) ||
			!bytes.Equal(work.RGB, []byte{1, 2, 3, 4, 5, 6, 0, 0, 0, 0, 0, 0}[:6*(2-i)]) {
			t.Fatal("worker received wrong frame or profile")
		}
	}
	if f.calls[0].ArtifactID == f.calls[1].ArtifactID {
		t.Fatal("different crops shared an identity")
	}
}

func TestCaptureOCRRejectsInvalidInputsBeforeInference(t *testing.T) {
	s, m, f, fg := ocrFixture(t)
	path := "/v1/captures/" + m.ID + "/ocr"
	in := ocrInput(m, "ocr/w480", capture.PixelRegion{Left: 2, Top: 3, Width: 2, Height: 1})
	valid := ocrBody(t, in)
	for _, body := range []string{"{}", valid + valid, strings.Repeat(" ", 4096) + valid,
		strings.Replace(valid, `"left":2`, `"left":null`, 1), strings.Replace(valid, `"left":2`, `"left":2,"left":0`, 1),
		strings.Replace(valid, `"left":2,`, "", 1), strings.Replace(valid, `"left":2`, `"left":9223372036854775807`, 1),
		strings.Replace(valid, `"width":2`, `"width":-2`, 1), strings.Replace(valid, `"top":3`, `"top":6`, 1),
		strings.Replace(valid, "expectedRule", "ExpectedRule", 1), strings.Replace(valid, `"region":`, `"pixels":"AA==","region":`, 1)} {
		assertErrorCode(t, ruleResponse(t, s, path, body, 400), "invalid_request")
	}
	ruleResponse(t, s, path, "", 405)
	ruleResponse(t, s, path+"?source=latest", valid, 400)
	ruleResponse(t, s, "/v1/captures/latest/ocr", valid, 404)
	ruleResponse(t, s, path, strings.Replace(valid, m.SHA256, strings.Repeat("a", 64), 1), 409)
	ruleResponse(t, s, path, strings.Replace(valid, "ocr/w480", "unknown", 1), 503)
	assertErrorCode(t, ruleResponse(t, s, path, strings.Replace(valid, m.Rule.Generation, strings.Repeat("f", 64), 1), 409), "rule_generation_conflict")
	fg.ProcessID++
	assertErrorCode(t, ruleResponse(t, s, path, valid, 409), "ocr_foreground_changed")
	if len(f.calls) > 0 {
		t.Fatal("invalid requests reached worker")
	}
}

func TestCaptureOCRRejectsUntrustedResults(t *testing.T) {
	s, m, f, fg := ocrFixture(t)
	path := "/v1/captures/" + m.ID + "/ocr"
	for _, profile := range []string{"ocr/text-regions", "ocr/w480"} {
		body := ocrBody(t, ocrInput(m, profile, capture.PixelRegion{Width: 2, Height: 1}))
		f.provider = "CPUExecutionProvider"
		assertErrorCode(t, ruleResponse(t, s, path, body, 502), "ocr_evidence_mismatch")
		f.provider = "DirectML"
		for _, corrupt := range []func(*ocrworker.Evidence){
			func(ev *ocrworker.Evidence) { ev.ArtifactID = "another" },
			func(ev *ocrworker.Evidence) { ev.CapturedAt = ev.CapturedAt.Add(-time.Second) },
			func(ev *ocrworker.Evidence) { ev.RGBSHA256 = m.SHA256 },
		} {
			f.corrupt = corrupt
			assertErrorCode(t, ruleResponse(t, s, path, body, 502), "ocr_evidence_mismatch")
		}
		f.corrupt = nil
		f.err = errors.New("private worker failure")
		reply := ruleResponse(t, s, path, body, 503)
		assertErrorCode(t, reply, "ocr_worker_unavailable")
		if bytes.Contains(reply, []byte("private worker")) {
			t.Fatal("private worker error in API response")
		}
		f.err = nil
		f.after = func() { fg.ProcessID++ }
		assertErrorCode(t, ruleResponse(t, s, path, body, 409), "ocr_foreground_changed")
		f.after = nil
		*fg = m.Foreground
	}
	if len(f.calls) != 12 {
		t.Fatal("unexpected retry or fallback", len(f.calls))
	}
}
