package evidencehttp

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidence"
	"github.com/qoli/WindowsAgent/internal/evidencestream"
)

const streamType = "application/vnd.windowsagent.evidence.v1"

func streamError(w http.ResponseWriter, err error) {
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
	default:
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
	status, err := s.controller.RunStatus(id)
	if err != nil {
		streamError(w, err)
		return
	}
	if status.State != evidence.RunRecording || status.EndsAt == nil || !time.Now().Before(*status.EndsAt) {
		streamError(w, evidence.ErrRunEnded)
		return
	}
	stamp, err := s.counter()
	if err != nil {
		streamError(w, err)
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
		streamError(w, err)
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
		streamError(w, evidencestream.ErrFull)
		return
	}
	id := r.PathValue("runId")
	packets, err := s.controller.History(id)
	if err != nil {
		streamError(w, err)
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
	w.Header().Set("Content-Type", streamType)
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
	header := struct {
		evidencestream.Packet
		Bytes  int    `json:"bytes"`
		SHA256 string `json:"sha256,omitempty"`
	}{Packet: p, Bytes: len(p.Pixels)}
	if len(p.Pixels) != 0 {
		sum := sha256.Sum256(p.Pixels)
		header.SHA256 = hex.EncodeToString(sum[:])
	}
	data, err := json.Marshal(header)
	if err != nil || len(data) > 256<<10 {
		return false
	}
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(data)))
	for _, part := range [][]byte{size[:], data, p.Pixels} {
		if len(part) == 0 {
			continue
		}
		if n, err := w.Write(part); err != nil || n != len(part) {
			return false
		}
	}
	return rc.Flush() == nil
}
