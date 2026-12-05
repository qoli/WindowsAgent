package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/actionrun"
	"github.com/qoli/WindowsAgent/internal/reactionaction"
)

func TestReactionRegistrationHTTP(t *testing.T) {
	expiresAt := time.Now().UTC()
	service := &fakeActionService{reactionResult: actionrun.Invocation{
		InvocationID: "act_test", State: actionrun.StateRunning, ExpiresAt: &expiresAt,
	}}
	server, _ := newTestServerWithActionService(t, service)
	const requestBody = `{"durationSeconds":30,"region":{"x1":0,"y1":0,"x2":40,"y2":30},"detector":"game/detect","onMatch":{"actionId":"game/stream","inputs":{}}}`
	register := func(body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/reaction-actions/register", strings.NewReader(body)))
		return response
	}
	accepted := register(requestBody)
	if accepted.Code != http.StatusAccepted || accepted.Header().Get("Location") != "/v1/action-invocations/act_test" ||
		!strings.Contains(accepted.Body.String(), `"expiresAt"`) || service.reaction.Region.X2 != 40 {
		t.Fatalf("response %d %s, request %+v", accepted.Code, accepted.Body, service.reaction)
	}
	missingCoordinate := register(strings.Replace(requestBody, `"x1":0,`, "", 1))
	if missingCoordinate.Code != http.StatusBadRequest || !strings.Contains(missingCoordinate.Body.String(), "invalid_reaction_request") {
		t.Fatalf("response %d %s", missingCoordinate.Code, missingCoordinate.Body)
	}
	service.reactionErr = &reactionaction.Error{
		Code: "REACTION_SOURCE_UNAVAILABLE", Stage: "opening-source", Cause: errors.New("Visual Log must be active"),
	}
	unavailable := register(requestBody)
	if unavailable.Code != http.StatusServiceUnavailable || !strings.Contains(unavailable.Body.String(), "reaction_source_unavailable") {
		t.Fatalf("response %d %s", unavailable.Code, unavailable.Body)
	}
}
