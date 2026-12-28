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
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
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
	"ocr/text-regions":{"runtime":"ppocr-onnx-dml-text-regions-worker-v1","residency":"while-rule-active","artifactId":"` + testDetector + `",
       "capturePresets":{"dark":{"detection":[{"filter":"contrast.fx","backend":"d3d11"}]}}},
	"ocr/w480":{"runtime":"ppocr-onnx-dml-worker-v1","residency":"while-rule-active","artifactId":"` + testRecognizer + `"}},
	"actions":{},"registrations":{},"ephemeralActionSequence":{"allowedActions":[]}}`
	if err := os.WriteFile(filepath.Join(dir, rules.RuleFilename), []byte(desc), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "Filters"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Filters", "contrast.fx"), []byte("int score(int3 c) { return c.r; }"), 0600); err != nil {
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
	if in.FX != nil && len(in.FX.Detection) == 1 {
		plan, _ := json.Marshal(in.FX)
		pass := in.FX.Detection[0]
		ev.Preprocessing = &ocrworker.Preprocessing{
			PlanSHA256:  ruleinventory.Hash(plan),
			Detection:   []ocrworker.PassEvidence{{Filter: pass.Filter, Backend: pass.Backend, SourceSHA256: pass.SourceSHA256, OutputSHA256: ruleinventory.Hash(in.RGB), Images: 1}},
			Recognition: []ocrworker.PassEvidence{},
		}
	}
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

func TestCaptureOCRAdmittedPresetAndIndependentRawRead(t *testing.T) {
	s, m, f, _ := ocrFixture(t)
	path := "/v1/captures/" + m.ID + "/ocr"
	in := ocrInput(m, "ocr/text-regions", capture.PixelRegion{Width: 3, Height: 2})
	raw := ocrBody(t, in)
	for _, extra := range []string{`"preset":null`, `"preset":""`, `"Preset":"dark"`, `"preset":{"detection":[]}`, `"preset":"dark","backend":"cpu"`, `"preset":"dark","preset":"dark"`, `"runtimeProfile":"ocr/w480"`} {
		body := strings.Replace(raw, `"region":`, extra+`,"region":`, 1)
		assertErrorCode(t, ruleResponse(t, s, path, body, 400), "invalid_request")
	}
	for _, preset := range []string{"missing", "../contrast.fx"} {
		in.Preset = preset
		assertErrorCode(t, ruleResponse(t, s, path, ocrBody(t, in), 503), "ocr_preset_unavailable")
	}
	if len(f.calls) != 0 {
		t.Fatal("invalid FX reached worker")
	}
	in.Preset = "dark"
	body := ocrBody(t, in)
	var result captureocr.Result
	b := ruleResponse(t, s, path, body, 200)
	if err := json.Unmarshal(b, &result); err != nil || result.Preset != "dark" || result.Detection == nil || result.Detection.Evidence.Preprocessing == nil {
		t.Fatal(string(b), err)
	}
	ruleResponse(t, s, path, raw, 200)
	if len(f.calls) != 2 || f.calls[0].FX == nil || f.calls[1].FX != nil || !bytes.Equal(f.calls[0].RGB, f.calls[1].RGB) || f.calls[0].Snapshot != f.calls[1].Snapshot {
		t.Fatal("changed pixels, plans or frame selection")
	}
	for _, corrupt := range []func(*ocrworker.Evidence){
		func(e *ocrworker.Evidence) { e.Preprocessing = nil },
		func(e *ocrworker.Evidence) { e.Preprocessing.PlanSHA256 = ruleinventory.Hash(nil) },
		func(e *ocrworker.Evidence) { e.Preprocessing.Detection[0].Backend = "cpu" },
		func(e *ocrworker.Evidence) { e.Preprocessing.Detection[0].Images = 0 },
	} {
		f.corrupt = corrupt
		assertErrorCode(t, ruleResponse(t, s, path, body, 502), "ocr_evidence_mismatch")
	}
	if len(f.calls) != 6 {
		t.Fatal("invalid evidence was retried")
	}
}

func TestCaptureOCRDoesNotQueueOrUseEvictedCapture(t *testing.T) {
	s, m, f, _ := ocrFixture(t)
	path := "/v1/captures/" + m.ID + "/ocr"
	in := ocrInput(m, "ocr/w480", capture.PixelRegion{Width: 3, Height: 2})
	body := ocrBody(t, in)
	// Re-enter from inside the worker while the frame is in use.
	f.after = func() { assertErrorCode(t, ruleResponse(t, s, path, body, 429), "ocr_busy") }
	ruleResponse(t, s, path, body, 200)
	f.after = nil
	if err := os.RemoveAll(filepath.Join(s.store.Root(), m.ID)); err != nil {
		t.Fatal(err)
	}
	assertErrorCode(t, ruleResponse(t, s, path, body, 404), "artifact_not_found")
	if len(f.calls) != 1 {
		t.Fatal("queued or reused a capture")
	}
}

func TestCaptureOCRDiscardsCanceledWork(t *testing.T) {
	s, m, f, _ := ocrFixture(t)
	in := ocrInput(m, "ocr/w480", capture.PixelRegion{Width: 3, Height: 2})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.after = cancel
	if result, err := s.ocr.Read(ctx, "test", m.ID, in); !errors.Is(err, context.Canceled) || result != nil {
		t.Fatal(result, err)
	}
	if result, err := s.ocr.Read(ctx, "test", m.ID, in); !errors.Is(err, context.Canceled) || result != nil || len(f.calls) != 1 {
		t.Fatal(result, err)
	}
}

func TestCaptureOCRBoundedFXCrop(t *testing.T) {
	s, _, f, _ := ocrFixture(t)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 513, 512))); err != nil {
		t.Fatal(err)
	}
	m := commitOCRFixture(t, s, buf.Bytes())
	path := "/v1/captures/" + m.ID + "/ocr"
	in := ocrInput(m, "ocr/text-regions", capture.PixelRegion{Width: 513, Height: 512})
	in.Preset = "dark"
	assertErrorCode(t, ruleResponse(t, s, path, ocrBody(t, in), 400), "invalid_request")
	in.Region.Width = 512
	ruleResponse(t, s, path, ocrBody(t, in), 200)
	if len(f.calls) != 1 {
		t.Fatal("oversized FX reached worker")
	}
}
