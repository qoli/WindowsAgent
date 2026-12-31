package evidencehttp

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidence"
	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencestream"
)

var runIDPattern = regexp.MustCompile(`^evr_[a-zA-Z0-9_-]{1,64}$`)
var readerIDPattern = regexp.MustCompile(`^evp_[a-f0-9]{32}$`)

func (s *Server) streamError(w http.ResponseWriter, r *http.Request, stage string, err error) {
	s.streamFailure(w, r, evidencepull.Trace{Stage: stage}, err)
}

func (s *Server) streamFailure(w http.ResponseWriter, r *http.Request, trace evidencepull.Trace, err error) {
	switch {
	case errors.Is(err, evidence.ErrRunNotFound):
		writeError(w, 404, "EVIDENCE_RUN_NOT_FOUND", err)
	case errors.Is(err, evidence.ErrRunEnded), errors.Is(err, evidencestream.ErrClosed):
		writeError(w, 409, "EVIDENCE_STREAM_INACTIVE", err)
	case errors.Is(err, evidencestream.ErrFull):
		writeError(w, 429, "EVIDENCE_STREAM_BUSY", err)
	case errors.Is(err, evidencestream.ErrNoHistory):
		writeError(w, 409, "EVIDENCE_HISTORY_UNAVAILABLE", err)
	case errors.Is(err, evidencestream.ErrRate):
		writeError(w, 400, "EVIDENCE_RATE_INVALID", err)
	case errors.Is(err, errReaderMissing):
		writeError(w, 404, "EVIDENCE_READER_NOT_FOUND", err)
	case errors.Is(err, errReaderBusy):
		writeError(w, 409, "EVIDENCE_READER_BUSY", err)
	default:
		// Only log bounded identifiers. Never log the URL, query, peer or headers.
		run, reader := r.PathValue("runId"), r.PathValue("readerId")
		if !runIDPattern.MatchString(run) {
			run = ""
		}
		if !readerIDPattern.MatchString(reader) {
			reader = ""
		}
		var nonce [16]byte
		var id string
		if _, e := rand.Read(nonce[:]); e == nil {
			id = hex.EncodeToString(nonce[:])
			w.Header().Set("X-Evidence-Diagnostic-Id", id)
		}
		s.logger.Error("EVIDENCE_STREAM_FAILED", "diagnosticId", id, "runId", run, "readerId", reader,
			"route", r.Pattern, "stage", trace.Stage, "sequence", trace.Sequence, "captureStarted100ns", trace.CaptureStarted100ns,
			"systemRelative100ns", trace.SystemRelative100ns, "counter100ns", trace.Counter100ns, "after100ns", trace.After100ns, "error", err)
		writeError(w, 500, "EVIDENCE_STREAM_FAILED", err)
	}
}

func validRead(w http.ResponseWriter, r *http.Request, query bool) bool {
	if r.Method != http.MethodGet || r.ContentLength != 0 || len(r.TransferEncoding) > 0 || !query && r.URL.RawQuery != "" {
		writeError(w, 400, "EVIDENCE_STREAM_REQUEST_INVALID", errors.New("expected bodyless GET with only declared parameters"))
		return false
	}
	return true
}

// Call after receiving an input receipt. No clock synchronization with the
// reader is needed. A later sequence alone cannot prove post-barrier capture.
func (s *Server) getBarrier(w http.ResponseWriter, r *http.Request) {
	if !validRead(w, r, false) {
		return
	}
	id := r.PathValue("runId")
	if _, err := s.activeRun(id); err != nil {
		s.streamError(w, r, "barrier_run", err)
		return
	}
	stamp, err := s.counter()
	if err != nil {
		s.streamError(w, r, "barrier_clock", err)
		return
	}
	writeJSON(w, 200, map[string]any{"runId": id, "after100ns": stamp})
}

func (s *Server) getStream(w http.ResponseWriter, r *http.Request) {
	if !validRead(w, r, true) {
		return
	}
	args, err := url.ParseQuery(r.URL.RawQuery)
	fps, parseErr := strconv.Atoi(args.Get("fps"))
	if err != nil || rejectUnknown(args, "fps") != nil || parseErr != nil || strconv.Itoa(fps) != args.Get("fps") {
		writeError(w, 400, "EVIDENCE_STREAM_REQUEST_INVALID", errors.New("stream requires one integer fps"))
		return
	}
	id := r.PathValue("runId")
	sub, err := s.controller.Subscribe(id, fps)
	if err != nil {
		s.streamError(w, r, "subscribe", err)
		return
	}
	defer sub.Close()
	if !beginStream(w) {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case p, ok := <-sub.Packets():
			if !ok {
				writePacket(w, evidencestream.Packet{Kind: "end", RunID: id})
				return
			}
			if !writePacket(w, p) {
				return
			}
		}
	}
}

func (s *Server) getHistory(w http.ResponseWriter, r *http.Request) {
	if !validRead(w, r, false) {
		return
	}
	// Only one snapshot may pin ring entries while acquisition continues.
	select {
	case s.history <- struct{}{}:
		defer func() { <-s.history }()
	default:
		s.streamError(w, r, "history_limit", evidencestream.ErrFull)
		return
	}
	id := r.PathValue("runId")
	packets, err := s.controller.History(id)
	if err != nil {
		s.streamError(w, r, "history", err)
		return
	}
	if !beginStream(w) {
		return
	}
	deadline := time.Now().Add(time.Minute)
	for i, p := range packets {
		if r.Context().Err() != nil || time.Now().After(deadline) || !writePacket(w, p) {
			return
		}
		packets[i] = evidencestream.Packet{}
	}
	writePacket(w, evidencestream.Packet{Kind: "end", RunID: id})
}

func beginStream(w http.ResponseWriter) bool {
	w.Header().Set("Content-Type", evidencestream.ContentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	return http.NewResponseController(w).Flush() == nil
}

// A big-endian uint32 JSON length, the UTF-8 header, then exactly "bytes"
// of immutable BGRX. A partial response without an end record is a failure.
func writePacket(w http.ResponseWriter, p evidencestream.Packet) bool {
	rc := http.NewResponseController(w)
	if err := rc.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return false
	}
	return evidencestream.WritePacket(w, p) == nil && rc.Flush() == nil
}
