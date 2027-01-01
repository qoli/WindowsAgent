package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/actionrun"
)

func TestDirectPointerEndpointAcceptsLiteralInputWithoutRule(t *testing.T) {
	server, _, _ := newTestServerAndRuleRoot(t, &fakeCapturer{status: testStatus(), result: testResult()}, time.Second)
	service := &fakeActionService{directKeyResult: actionrun.Invocation{InvocationID: "act_pointer", State: actionrun.StateRunning}}
	server.actions = service
	body := `{"schemaVersion":1,"operation":"click","expectedForeground":{"processId":42,"executableName":"Fixture.exe","executablePath":"C:\\Apps\\Fixture.exe"},"x":2000,"y":1000,"holdMs":40}`
	for _, extra := range []string{"", `,"ruleId":"invented.exe"`, `,"x":1`} {
		input := strings.TrimSuffix(body, "}") + extra + "}"
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/pointer-inputs/invoke", strings.NewReader(input)))
		if extra == "" {
			if response.Code != http.StatusAccepted || response.Header().Get("Location") != "/v1/action-invocations/act_pointer" || service.directPointer.X == nil || *service.directPointer.X != 2000 {
				t.Fatalf("status=%d body=%s request=%+v", response.Code, response.Body.String(), service.directPointer)
			}
		} else if response.Code != http.StatusBadRequest {
			t.Fatalf("invalid request accepted: status=%d body=%s", response.Code, response.Body.String())
		}
	}
}

func TestPointerGestureRequestShapes(t *testing.T) {
	server, _, _ := newTestServerAndRuleRoot(t, &fakeCapturer{status: testStatus(), result: testResult()}, time.Second)
	const prefix = `{"schemaVersion":1,"expectedForeground":{"processId":42,"executableName":"Fixture.exe","executablePath":"C:\\Apps\\Fixture.exe"},"operation":`
	for _, tc := range []struct {
		body  string
		valid bool
	}{
		{`"move","x":0,"y":5,"springMove":true`, true},
		{`"move","x":0,"y":5,"springMove":null`, false},
		{`"click","x":0,"y":5,"holdMs":60,"springMove":true`, true},
		{`"modified-click","x":0,"y":5,"holdMs":60,"springMove":true,"chord":{"button":"LEFT","keys":["Key_LeftShift"]}`, true},
		{`"drag","x":0,"y":5,"toX":1,"toY":2,"durationMs":60,"springMove":true,"springDrag":true`, true},
		{`"right-click","x":0,"y":5,"holdMs":60,"springMove":true`, true},
		{`"modified-click","x":0,"y":5,"holdMs":60,"springMove":true,"chord":{"button":"RIGHT","keys":["Key_LeftShift"]}`, true},
		{`"scroll","x":0,"y":5,"notches":1,"springMove":true`, false},
		{`"state","springMove":true`, false},
		{`"state"`, true}, {`"state","x":0`, false}, {`"move","x":0,"y":0`, true}, {`"move","x":-1,"y":1`, false},
		{`"drag","x":20,"y":5,"toX":0,"toY":7,"durationMs":50`, true},
		{`"drag","x":20,"y":5,"toX":0,"toY":7,"durationMs":50,"springDrag":true`, true},
		{`"drag","x":20,"y":5,"toX":0,"toY":7,"durationMs":50,"springDrag":null`, false},
		{`"move","x":20,"y":5,"springDrag":true`, false},
		{`"drag","x":20,"y":5,"toX":0,"durationMs":50`, false},
		{`"drag","x":20,"y":5,"toX":20,"toY":5,"durationMs":50`, true},
		{`"drag","x":20,"y":5,"toX":0,"toY":7,"durationMs":50,"dragTrace":{}`, false},
		{`"drag","x":20,"y":5,"toX":1,"toY":5,"durationMs":2001`, false},
		{`"right-click","x":20,"y":5,"holdMs":50`, true}, {`"right-click","x":20,"y":5`, false},
		{`"modified-click","x":0,"y":0,"holdMs":60,"chord":{"button":"LEFT","keys":["Key_LeftControl"]}`, true},
		{`"modified-click","x":1,"y":2,"holdMs":60,"chord":{"button":"RIGHT","keys":["Key_LeftWin","Key_LeftShift"]}`, true},
		{`"modified-click","x":0,"y":0,"holdMs":60,"chord":{"button":"LEFT","modifiers":"CTRL","keys":["Key_LeftWin"]}`, false},
		{`"modified-click","x":0,"y":0,"holdMs":60`, false},
		{`"click","x":0,"y":0,"holdMs":60,"chord":null`, false},
		{`"click","x":0,"y":0,"holdMs":60,"chord":{"button":"LEFT","keys":["Key_LeftControl"]}`, false},
		{`"modified-click","x":0,"y":0,"holdMs":60,"chord":{"button":"LEFT","keys":["Key_A"]}`, false},
		{`"modified-click","x":0,"y":0,"holdMs":60,"chord":{"button":"LEFT","Button":"RIGHT","keys":["Key_LeftShift"]}`, false},
		{`"modified-click","x":0,"y":0,"holdMs":60,"Operation":"click"`, false},
		{`"modified-click","x":0,"y":0,"holdMs":60,"chord":{"button":"LEFT","keys":["Key_LeftWin"]},"CHORD":null,"Operation":"click"`, false},
		{`"scroll","x":20,"y":5,"notches":-1`, true}, {`"scroll","x":20,"y":5,"notches":0`, false},
		{`"scroll","x":20,"y":5,"notches":13`, false}, {`"scroll","x":20,"y":5,"notches":1,"holdMs":30`, false},
		{`"click","x":1,"y":2,"toX":3,"holdMs":50`, false}, {`"down","x":1,"y":2`, false},
	} {
		service := &fakeActionService{directKeyResult: actionrun.Invocation{InvocationID: "act_pointer", State: actionrun.StateRunning}}
		server.actions = service
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/pointer-inputs/invoke", strings.NewReader(prefix+tc.body+"}")))
		want := http.StatusBadRequest
		if tc.valid {
			want = http.StatusAccepted
		}
		if w.Code != want || (service.directPointer.Operation != "") != tc.valid {
			t.Errorf("body=%s status=%d response=%s", tc.body, w.Code, w.Body.String())
		}
	}
}
