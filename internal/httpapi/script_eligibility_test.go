package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/actionlaunch"
	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/ocrworker"
	"github.com/qoli/WindowsAgent/internal/rules"
)

func TestScriptCatalogAndInvocationAgree(t *testing.T) {
	exec := &fakeScriptExecutor{result: json.RawMessage(`{"ok":true,"output":{"ok":true}}`)}
	server, _, root := newTestServerAndRuleRootWithExecutor(t, &fakeCapturer{}, time.Second, exec)
	// Exercise the production Script adapter with a recording observation launcher.
	adapter, err := actionlaunch.New(server.rules, exec, struct{ capture.RegionCapturer }{}, struct{ ocrworker.Recognizer }{},
		struct{ actionlaunch.InputExecutor }{}, struct{ actionlaunch.PointerExecutor }{}, func() (foreground.Info, error) { return foreground.Info{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	server.scripts = adapter
	writeTestScriptPackage(t, filepath.Join(root, "Actions", "status"))
	const descriptor = `{
 "schemaVersion":6,"description":"Script eligibility","runtimeProfiles":{},
 "actions":{
 "game/status":{"path":"Actions/status","runtime":"windows-observation-v1","execution":{"completion":"return"},"registrableAs":[]},
 "game/private":{"path":"Actions/status","runtime":"windows-observation-v1","exposure":"internal","execution":{"completion":"return"},"registrableAs":[]},
 "game/key":{"path":"Actions/status","runtime":"windows-key-action-v1","execution":{"completion":"return"},"registrableAs":[]},
 "game/pointer":{"path":"Actions/status","runtime":"windows-pointer-action-v1","execution":{"completion":"return"},"registrableAs":[]},
 "game/composite":{"path":"Actions/status","runtime":"windows-composite-action-v1","execution":{"completion":"return"},"registrableAs":[]},
 "game/stream":{"path":"Actions/status","runtime":"windows-streaming-action-v1","execution":{"completion":"stream","lifecycle":"linear","interruptible":true},"registrableAs":[]},
 "game/nonfinite":{"path":"Actions/status","runtime":"windows-observation-v1","execution":{"completion":"stream","lifecycle":"linear","interruptible":true},"registrableAs":[]}
 },"ephemeralActionSequence":{"allowedActions":[]},"registrations":{}
 }`
	if err := os.WriteFile(filepath.Join(root, rules.RuleFilename), []byte(descriptor), 0600); err != nil {
		t.Fatal(err)
	}
	rr := httptest.NewRecorder()
	server.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/v1/rules/game.exe/scripts", nil))
	var catalog scriptCatalogResponse
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &catalog) != nil || len(catalog.Scripts) != 1 || catalog.Scripts[0].ID != "game/status" {
		t.Errorf("catalog: %d %s", rr.Code, rr.Body.String())
	}
	for _, id := range []string{"game/status", "game/private", "game/key", "game/pointer", "game/composite", "game/stream", "game/nonfinite", "game/missing"} {
		t.Run(id, func(t *testing.T) {
			before := exec.calls
			response := httptest.NewRecorder()
			server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/scripts/run", strings.NewReader(`{"capability":"`+id+`","inputs":{}}`)))
			if id == "game/status" {
				var result actionlaunch.Result
				if response.Code != 200 || exec.calls != before+1 || exec.invocation.PublicRuleID != "game.exe" ||
					json.Unmarshal(response.Body.Bytes(), &result) != nil || result.RuleID != "game.exe" || result.ActionID != id || result.Runtime != rules.ObservationRuntimeV1 || string(result.Output) != `{"ok":true}` {
					t.Fatalf("public observation: %d %s", response.Code, response.Body.String())
				}
				return
			}
			if response.Code != 404 || exec.calls != before {
				t.Fatalf("status=%d dispatches=%d want 404 with no dispatch", response.Code, exec.calls-before)
			}
			assertErrorCode(t, response.Body.Bytes(), "script_not_found")
		})
	}

	for _, field := range []string{`"publicRuleId":"other.exe"`, `"sequence":true`} {
		before := exec.calls
		res := httptest.NewRecorder()
		server.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/v1/scripts/run", strings.NewReader(`{"capability":"game/status","inputs":{},`+field+`}`)))
		if res.Code != 400 || exec.calls != before {
			t.Fatalf("accepted client constraint %s", field)
		}
	}
	// A hot publication between selection and the observation process must fail closed.
	bound := exec.invocation
	// The public call has released its immutable package. Verify live
	// eligibility independently of that package lifetime.
	if bound.Snapshot == nil {
		t.Fatal("observation not pinned")
	}
	if _, err := os.Stat(bound.Snapshot.Root()); !os.IsNotExist(err) {
		t.Fatal("snapshot not released")
	}
	bound.Snapshot = nil
	if _, err := bound.ResolveScript(server.rules); err != nil {
		t.Fatal(err)
	}
	bound.Sequence = true
	if _, err := bound.ResolveScript(server.rules); err == nil {
		t.Fatal("observation outside the sequence allowlist accepted")
	}
	bound.Sequence = false
	bound.PublicRuleID = "other.exe"
	if _, err := bound.ResolveScript(server.rules); err == nil {
		t.Fatal("changed Rule owner accepted")
	}
	updated := strings.Replace(descriptor, `"game/status":{`, `"game/status":{"exposure":"internal",`, 1)
	if err := os.WriteFile(filepath.Join(root, rules.RuleFilename), []byte(updated), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.invocation.ResolveScript(server.rules); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("hidden after dispatch: %v", err)
	}
}
