package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"

	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

func (s *Server) handleDirectPointerInvoke(w http.ResponseWriter, r *http.Request, requestID string) {
	r.Body = http.MaxBytesReader(w, r.Body, maxKeyInputBody)
	defer r.Body.Close()
	data, err := io.ReadAll(r.Body)
	if err == nil {
		err = strictjson.Validate(data)
	}
	var request pointeraction.DirectClickRequest
	if err == nil {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		err = decoder.Decode(&request)
	}
	if err == nil {
		err = request.Validate()
	}
	if err == nil {
		err = checkClickShape(data, request)
	}
	if err != nil {
		writeError(w, requestID, http.StatusBadRequest, "invalid_pointer_input_request", err.Error())
		return
	}
	result, err := s.actions.InvokeDirectPointer(r.Context(), request)
	if err != nil {
		s.writeActionError(w, requestID, err)
		return
	}
	w.Header().Set("Location", "/v1/action-invocations/"+result.InvocationID)
	s.logger.InfoContext(r.Context(), "direct_pointer_input_invoked", "request_id", requestID, "invocation_id", result.InvocationID,
		"operation", request.Operation, "expected_foreground_process_id", request.ExpectedForeground.ProcessID, "state", result.State)
	writeJSON(w, http.StatusAccepted, result)
}

// encoding/json accepts case aliases and treats null as an omitted pointer.
// Never let an ambiguous combination degrade to a plain click. Preserve the
// existing optional fields on requests that do not specify a chord.
func checkClickShape(data []byte, request pointeraction.DirectClickRequest) error {
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for key := range fields {
		if strings.EqualFold(key, "springMove") && (key != "springMove" || fields[key] == nil) {
			return errors.New("springMove requires a boolean")
		}
		if strings.EqualFold(key, "springDrag") && (key != "springDrag" || fields[key] == nil || request.Operation != "drag") {
			return errors.New("springDrag requires a boolean on a drag")
		}
		if strings.EqualFold(key, "operation") && key != "operation" || strings.EqualFold(key, "chord") && (key != "chord" || request.Chord == nil) {
			return errors.New("ambiguous pointer operation or chord")
		}
	}
	if request.Chord != nil {
		b, err := json.Marshal(request)
		var expected map[string]any
		if err != nil || json.Unmarshal(b, &expected) != nil || !reflect.DeepEqual(fields, expected) {
			return errors.New("modified-click requires exact fields")
		}
	}
	return nil
}
