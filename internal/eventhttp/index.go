package eventhttp

import (
	"errors"
	"net/http"

	"github.com/qoli/WindowsAgent/internal/eventstream"
)

func cursorError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, eventstream.ErrCursorAhead):
		writeError(w, http.StatusConflict, "event_cursor_ahead", err.Error())
	case errors.Is(err, eventstream.ErrCursorExpired):
		writeError(w, http.StatusGone, "event_cursor_expired", err.Error())
	default:
		return false
	}
	return true
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeError(w, http.StatusUnauthorized, "unauthorized", "a valid local event API token is required")
		return
	}
	if r.Method != http.MethodGet {
		methodNotAllowed(w, http.MethodGet)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	q := r.URL.Query()
	invalid := func() { writeError(w, http.StatusBadRequest, "invalid_index_request", "invalid index query") }
	var result any
	var err error
	if r.URL.Path == "/v1/events/cursor" {
		if len(q) > 0 {
			if len(q) != 1 || len(q["after"]) != 1 {
				invalid()
				return
			}
			after, parseErr := parseUintQuery(r, "after", true)
			if parseErr != nil {
				invalid()
				return
			}
			err = s.store.CheckCursor(r.Context(), after)
			if cursorError(w, err) {
				return
			}
		}
		if err == nil {
			var last uint64
			last, err = s.store.LastSequence()
			result = map[string]uint64{"lastSequence": last}
		}
	} else if len(q) == 1 && len(q["id"]) == 1 && eventstream.ValidateStreamName(q.Get("id")) == nil {
		result, err = s.store.LookupAction(r.Context(), q.Get("id"))
	} else if len(q) == 1 && len(q["pendingAfter"]) == 1 && (q.Get("pendingAfter") == "" || eventstream.ValidateStreamName(q.Get("pendingAfter")) == nil) {
		result, err = s.store.PendingActions(r.Context(), q.Get("pendingAfter"))
	} else {
		invalid()
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "event_index_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}
