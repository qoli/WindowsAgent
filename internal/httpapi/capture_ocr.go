package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/qoli/WindowsAgent/internal/captureocr"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

func decodeCaptureOCR(w http.ResponseWriter, r *http.Request) (captureocr.Request, error) {
	var req captureocr.Request
	defer r.Body.Close()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err != nil || r.URL.RawQuery != "" || strictjson.Validate(body) != nil {
		return req, captureocr.ErrInvalid
	}
	// Every coordinate is required, even if it is zero. Reject case aliases
	// (encoding/json otherwise folds field names) and explicit nulls.
	var fields, box map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil || json.Unmarshal(body, &req) != nil {
		return req, captureocr.ErrInvalid
	}
	if _, present := fields["preset"]; present {
		if req.Preset == "" {
			return req, captureocr.ErrInvalid
		}
		delete(fields, "preset")
	}
	if len(fields) != 5 || fields["expectedProcessId"] == nil || fields["sha256"] == nil ||
		fields["runtimeProfile"] == nil || fields["expectedRule"] == nil || validateExpectation(body, &req.ExpectedRule) != nil ||
		json.Unmarshal(fields["region"], &box) != nil || len(box) != 4 {
		return req, captureocr.ErrInvalid
	}
	for _, name := range []string{"left", "top", "width", "height"} {
		if box[name] == nil || bytes.Equal(box[name], []byte("null")) {
			return req, captureocr.ErrInvalid
		}
	}
	return req, nil
}

func (s *Server) handleCaptureOCR(w http.ResponseWriter, r *http.Request, requestID, id string) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, requestID, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	req, err := decodeCaptureOCR(w, r)
	if err != nil {
		writeError(w, requestID, http.StatusBadRequest, "invalid_request", "invalid capture OCR request")
		return
	}
	result, err := s.ocr.Read(r.Context(), requestID, id, req)
	if err != nil {
		if writeGenerationConflict(w, requestID, err) {
			return
		}
		for _, failure := range []struct {
			err    error
			status int
			code   string
		}{
			{captureocr.ErrInvalid, http.StatusBadRequest, "invalid_request"},
			{captureocr.ErrBusy, http.StatusTooManyRequests, "ocr_busy"},
			{captureocr.ErrStale, http.StatusGone, "ocr_stale"},
			{captureocr.ErrFocus, http.StatusConflict, "ocr_foreground_changed"},
			{captureocr.ErrSource, http.StatusConflict, "ocr_source_mismatch"},
			{captureocr.ErrPreset, http.StatusServiceUnavailable, "ocr_preset_unavailable"},
			{captureocr.ErrProfile, http.StatusServiceUnavailable, "ocr_profile_unavailable"},
			{captureocr.ErrWorker, http.StatusServiceUnavailable, "ocr_worker_unavailable"},
			{captureocr.ErrEvidence, http.StatusBadGateway, "ocr_evidence_mismatch"},
		} {
			if errors.Is(err, failure.err) {
				s.logger.WarnContext(r.Context(), "capture_ocr_failed", "request_id", requestID, "code", failure.code)
				writeError(w, requestID, failure.status, failure.code, failure.err.Error())
				return
			}
		}
		s.writeMappedError(w, requestID, err)
		return
	}
	var provider, detector, recognizer string
	var adapter int
	if result.Detection != nil {
		m := result.Detection.Models
		provider, adapter, detector, recognizer = m.Provider, m.AdapterIndex, m.DetectionArtifactID, m.RecognitionArtifactID
	} else {
		m := result.Line.Model
		provider, adapter, recognizer = m.Provider, m.AdapterIndex, m.ArtifactID
	}
	s.logger.InfoContext(r.Context(), "capture_ocr_completed", "request_id", requestID, "capture_id", id,
		"profile_id", result.RuntimeProfile, "preset", result.Preset, "provider", provider, "adapter", adapter, "detector", detector, "recognizer", recognizer)
	writeJSON(w, http.StatusOK, result)
}
