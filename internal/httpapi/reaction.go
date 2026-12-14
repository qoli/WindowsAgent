package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/qoli/WindowsAgent/internal/reactionaction"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

func (s *Server) handleReactionRegistration(w http.ResponseWriter, r *http.Request, requestID string) {
	request, err := decodeReactionRegistration(w, r)
	if err != nil {
		writeError(w, requestID, http.StatusBadRequest, "invalid_reaction_request", err.Error())
		return
	}
	result, err := s.actions.RegisterReaction(r.Context(), request)
	if err != nil {
		var reactionErr *reactionaction.Error
		if errors.As(err, &reactionErr) && reactionErr.Code == "REACTION_SOURCE_UNAVAILABLE" {
			writeError(w, requestID, http.StatusServiceUnavailable, strings.ToLower(reactionErr.Code), reactionErr.Error())
			return
		}
		s.writeActionError(w, requestID, err)
		return
	}
	w.Header().Set("Location", "/v1/action-invocations/"+result.InvocationID)
	s.logger.InfoContext(r.Context(), "reaction_action_registered",
		"request_id", requestID, "invocation_id", result.InvocationID, "rule_id", result.RuleID,
		"detector", request.Detector, "target_action_id", request.OnMatch.ActionID, "expires_at", result.ExpiresAt)
	writeJSON(w, http.StatusAccepted, result)
}

func decodeReactionRegistration(w http.ResponseWriter, r *http.Request) (reactionaction.Request, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSequenceBody)
	defer r.Body.Close()
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return reactionaction.Request{}, err
	}
	if err := strictjson.Validate(data); err != nil {
		return reactionaction.Request{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	var request reactionaction.Request
	if err := decoder.Decode(&request); err != nil {
		return reactionaction.Request{}, err
	}
	if err := validateExpectation(data, request.ExpectedRule); err != nil {
		return reactionaction.Request{}, err
	}
	return request, request.Validate()
}
