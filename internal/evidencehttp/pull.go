package evidencehttp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidence"
	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/videocapture"
)

const readerPath = "/v1/evidence/runs/{runId}/readers"

func (s *Server) registerPull(mux *http.ServeMux, auth func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/evidence/runs/{runId}/barrier", auth(s.getBarrier))
	mux.HandleFunc("POST "+readerPath, auth(s.openReader))
	mux.HandleFunc("GET "+readerPath+"/{readerId}/frame", auth(s.pullFrame))
	mux.HandleFunc("DELETE "+readerPath+"/{readerId}", auth(s.closeReader))
}

// PullHandler exposes only the read plane. Never give the TLS listener the
// loopback mux, even for a successfully authenticated reader.
func (s *Server) PullHandler() http.Handler {
	return s.pullHandler("")
}

func (s *Server) pullHandler(runID string) http.Handler {
	mux := http.NewServeMux()
	s.registerPull(mux, func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0]) == 0 {
				writeError(w, 401, "UNAUTHORIZED", errors.New("verified client certificate required"))
				return
			}
			if runID != "" && r.PathValue("runId") != runID {
				s.streamError(w, r, "ownership", evidence.ErrRunNotFound)
				return
			}
			next(w, r)
		}
	})
	return mux
}

// EnablePullConnect is called once at composition, only for an explicit
// outbound profile. Neither the peer nor the caller can select a destination.
func (s *Server) EnablePullConnect(remote *evidencepull.Remote) {
	s.handler.HandleFunc("POST /v1/evidence/runs/{runId}/connect", s.auth(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength != 0 || len(r.TransferEncoding) > 0 || r.URL.RawQuery != "" {
			writeError(w, 400, "EVIDENCE_CONNECT_INVALID", errors.New("connect accepts no body or query parameters"))
			return
		}
		id := r.PathValue("runId")
		acquisition, err := s.controller.Acquisition(id)
		if err != nil {
			s.streamError(w, r, "connect", err)
			return
		}
		if err := remote.Connect(r.Context(), acquisition, s.pullHandler(id)); err != nil {
			if errors.Is(err, evidencepull.ErrConnected) {
				writeError(w, 409, "EVIDENCE_ALREADY_CONNECTED", err)
			} else {
				writeError(w, 502, "EVIDENCE_CONNECT_FAILED", err)
			}
			return
		}
		writeJSON(w, 200, map[string]string{"protocol": "windows-evidence-pull-v1", "runId": id})
	}))
}

func (s *Server) activeRun(id string) (evidence.RunStatus, error) {
	status, err := s.controller.RunStatus(id)
	if err != nil {
		return status, err
	}
	if status.RunID != id || status.State != evidence.RunRecording || status.EndsAt == nil || !time.Now().Before(*status.EndsAt) {
		return status, evidence.ErrRunEnded
	}
	return status, nil
}

func (s *Server) openReader(w http.ResponseWriter, r *http.Request) {
	args, err := url.ParseQuery(r.URL.RawQuery)
	fps, parseErr := strconv.Atoi(args.Get("fps"))
	if r.ContentLength != 0 || len(r.TransferEncoding) > 0 || err != nil || rejectUnknown(args, "fps") != nil || parseErr != nil || strconv.Itoa(fps) != args.Get("fps") || !videocapture.ValidFPS(fps) {
		writeError(w, 400, "EVIDENCE_READER_INVALID", errors.New("expected a bodyless request with one fps from 1 through 30"))
		return
	}
	key := keyFor(r)
	run, err := s.activeRun(key.run)
	if err != nil {
		s.streamError(w, r, "open_run", err)
		return
	}
	acquisition, err := s.controller.Acquisition(key.run)
	if err != nil {
		s.streamError(w, r, "acquisition", err)
		return
	}
	sub, err := s.controller.Subscribe(key.run, fps)
	if err != nil {
		s.streamError(w, r, "subscribe", err)
		return
	}
	id, err := s.readers.add(key, sub, acquisition.Done())
	if err != nil {
		s.streamError(w, r, "register", err)
		return
	}
	path := "/v1/evidence/runs/" + url.PathEscape(key.run) + "/readers/" + id
	w.Header().Set("Location", path)
	writeJSON(w, 201, map[string]any{
		"protocol": "windows-evidence-pull-v1", "runId": key.run, "readerId": id, "fps": fps,
		"endsAt": run.EndsAt, "idleSeconds": int(s.readers.idle / time.Second), "encoding": evidencepull.Encoding,
		"frame": path + "/frame",
	})
}

func (s *Server) closeReader(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength != 0 || len(r.TransferEncoding) > 0 || r.URL.RawQuery != "" {
		writeError(w, 400, "EVIDENCE_READER_INVALID", errors.New("DELETE accepts no body or query parameters"))
		return
	}
	if !s.readers.remove(keyFor(r)) {
		s.streamError(w, r, "close", errReaderMissing)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func parsePull(raw string) (evidencepull.Request, bool, error) {
	var req evidencepull.Request
	args, err := url.ParseQuery(raw)
	invalid := errors.New("invalid Evidence pull parameters")
	if err != nil || rejectUnknown(args, "afterSequence", "after100ns", "fresh", "maxAgeMs", "waitMs", "knownSha256") != nil {
		return req, false, invalid
	}
	number := func(k string, def, upper uint64) uint64 {
		if !args.Has(k) {
			return def
		}
		v, e := strconv.ParseUint(args.Get(k), 10, 64)
		if e != nil || strconv.FormatUint(v, 10) != args.Get(k) || v > upper {
			err = invalid
			return 0
		}
		return v
	}
	req.AfterSequence = number("afterSequence", 0, ^uint64(0))
	req.After100ns = int64(number("after100ns", 0, 1<<63-1))
	req.MaxAge = time.Duration(number("maxAgeMs", 1000, 5000)) * time.Millisecond
	req.Wait = time.Duration(number("waitMs", 2000, uint64(evidencepull.MaxWait/time.Millisecond))) * time.Millisecond
	fresh := args.Has("fresh")
	if err != nil || req.MaxAge == 0 || fresh && (args.Get("fresh") != "1" || args.Has("after100ns")) {
		return req, false, invalid
	}
	if args.Has("knownSha256") {
		v := args.Get("knownSha256")
		if len(v) != sha256.Size*2 || strings.ToLower(v) != v {
			return req, false, invalid
		}
		if _, err := hex.DecodeString(v); err != nil {
			return req, false, invalid
		}
		req.KnownSHA256 = v
	}
	return req, fresh, nil
}

func (s *Server) pullFrame(w http.ResponseWriter, r *http.Request) {
	if !validRead(w, r, true) {
		return
	}
	req, fresh, err := parsePull(r.URL.RawQuery)
	if err != nil {
		writeError(w, 400, "EVIDENCE_PULL_INVALID", err)
		return
	}
	key := keyFor(r)
	run, err := s.activeRun(key.run)
	if err != nil {
		s.streamError(w, r, "active_run", err)
		return
	}
	reader, err := s.readers.acquire(key)
	if err != nil {
		s.streamError(w, r, "acquire", err)
		return
	}
	defer s.readers.release(reader)
	if fresh {
		// Fuse a post-receipt barrier and pull in one network round trip.
		req.After100ns, err = s.counter()
		if err != nil {
			s.streamError(w, r, "fresh_clock", err)
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Evidence-After100ns", strconv.FormatInt(req.After100ns, 10))
	ctx, cancel := context.WithDeadline(r.Context(), *run.EndsAt)
	defer cancel()
	var trace evidencepull.Trace
	reply, err := s.readers.encoder.Next(ctx, reader.sub, key.id, req, s.counter, &trace)
	if reply != nil {
		defer reply.Release()
	}
	if r.Context().Err() != nil {
		return
	}
	if _, stateErr := s.activeRun(key.run); stateErr != nil {
		trace.Stage = "recheck_run"
		s.streamFailure(w, r, trace, stateErr)
		return
	}
	switch {
	case errors.Is(err, evidencepull.ErrTimeout):
		w.WriteHeader(http.StatusNoContent)
		return
	case errors.Is(err, evidencepull.ErrStale):
		writeError(w, 409, "EVIDENCE_FRAME_STALE", err)
		return
	case err != nil:
		s.streamFailure(w, r, trace, err)
		return
	}
	prefix, err := reply.Prefix()
	if err != nil {
		trace.Stage = "prefix"
		s.streamFailure(w, r, trace, err)
		return
	}
	rc := http.NewResponseController(w)
	if err := rc.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		trace.Stage = "write_deadline"
		s.streamFailure(w, r, trace, err)
		return
	}
	w.Header().Set("Content-Type", evidencepull.ContentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(prefix)+reply.Bytes))
	if err := reply.Write(w, prefix); err != nil {
		panic(http.ErrAbortHandler)
	}
}
