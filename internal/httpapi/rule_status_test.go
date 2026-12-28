package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/artifact"
	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
)

func installedFixture(t *testing.T) (*Server, *fakeScriptExecutor, rules.Activation, string) {
	t.Helper()
	executor := &fakeScriptExecutor{result: json.RawMessage(`{"ok":true}`)}
	s, _ := newTestServerWithExecutor(t, &fakeCapturer{status: testStatus(), result: testResult()}, time.Second, executor)
	root := s.rules.Root()
	const id = "game.exe"
	dir := filepath.Join(root, id)
	if err := os.Remove(filepath.Join(dir, rules.AgentsFilename)); err != nil {
		t.Fatal(err)
	}
	writeTestScriptPackage(t, filepath.Join(dir, "Actions", "status"))
	entry, dest := installFixtureDir(t, s, id)
	return s, executor, entry, dest
}

func installFixtureDir(t *testing.T, s *Server, id string) (rules.Activation, string) {
	t.Helper()
	root := s.rules.Root()
	dir := filepath.Join(root, id)
	tree, err := ruleinventory.Scan(context.Background(), dir, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	entry := rules.Activation{Generation: ruleinventory.Digest(tree.Entries), DeploymentID: strings.Repeat("1", 32),
		InstalledAt: time.Now().UTC(), Source: rules.Source{GitRevision: strings.Repeat("b", 40), Dirty: true}}
	tmp := filepath.Join(root, "temporary")
	if err = os.Rename(dir, tmp); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "versions", entry.Generation)
	if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(tmp, dest); err != nil {
		t.Fatal(err)
	}
	idx := rules.EmptyIndex()
	idx.Rules[id] = entry
	if err = rulefs.WriteJSON(filepath.Join(root, rules.ActiveFile), idx); err != nil {
		t.Fatal(err)
	}
	s.rules, err = rules.OpenInstalled(root)
	if err != nil {
		t.Fatal(err)
	}
	return entry, dest
}

func ruleResponse(t *testing.T, s *Server, path, body string, want int) []byte {
	t.Helper()
	method := "GET"
	if body != "" {
		method = "POST"
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s returned %d: %s", path, w.Code, w.Body.String())
	}
	return w.Body.Bytes()
}

func TestInstalledRuleStatusAndCaptureAgree(t *testing.T) {
	s, executor, entry, dir := installedFixture(t)
	const status = "/v1/rules/game.exe/status"
	var list rules.InstallationList
	b := ruleResponse(t, s, "/v1/rules", "", 200)
	if err := json.Unmarshal(b, &list); err != nil || len(list.Rules) != 1 {
		t.Fatal(err, string(b))
	}
	item := list.Rules[0]
	if item.Activation != entry || item.SchemaVersion != 7 || item.RuleID != "game.exe" || item.ActionCount != 1 || item.PublicActionCount != 1 || !item.SupportsExpectedRule || item.ActiveInvocations == nil {
		t.Fatal(item)
	}
	expected, _ := json.Marshal(item)
	if got := ruleResponse(t, s, status, "", 200); !bytes.Equal(bytes.TrimSpace(got), expected) || bytes.Contains(got, []byte("inputs")) || bytes.Contains(got, []byte("versions")) {
		t.Fatal(string(got))
	}
	ruleResponse(t, s, "/v1/rules/Game.exe/status", "", 404)
	ruleResponse(t, s, "/v1/rules", "{}", 405)
	ruleResponse(t, s, status, "{}", 405)
	var cap artifact.Metadata
	if err := json.Unmarshal(ruleResponse(t, s, "/v1/captures", `{"include_cursor":false}`, 201), &cap); err != nil || cap.Rule.Generation != entry.Generation || cap.Rule.SchemaVersion != 7 {
		t.Fatal(err, cap.Rule)
	}
	for _, path := range []string{"/v1/rules/game.exe/scripts", "/v3/rules/game.exe/actions", "/v3/rules/game.exe/registrations", "/v4/rules/game.exe/runtimes"} {
		var catalog struct{ Generation string }
		if err := json.Unmarshal(ruleResponse(t, s, path, "", 200), &catalog); err != nil || catalog.Generation != entry.Generation {
			t.Fatal(path, err)
		}
	}
	const run = "/v1/scripts/run"
	body := `{"capability":"game/status","inputs":{},"expectedRule":{"id":"game.exe","generation":"` + entry.Generation + `"}}`
	for _, bad := range []string{strings.Replace(body, entry.Generation, strings.Repeat("a", 64), 1), strings.Replace(body, "game.exe", "other.exe", 1)} {
		var errBody ErrorEnvelope
		if err := json.Unmarshal(ruleResponse(t, s, run, bad, 409), &errBody); err != nil || errBody.Error.Code != "rule_generation_conflict" || errBody.Error.Expected == nil || errBody.Error.Actual == nil || errBody.Error.Actual.Generation != entry.Generation || errBody.Error.RequestID == "" || executor.calls != 0 {
			t.Fatal(err, errBody)
		}
	}
	ruleResponse(t, s, run, body, 200)
	if executor.calls != 1 || executor.invocation.Snapshot == nil || executor.invocation.ExpectedRule.Generation != entry.Generation {
		t.Fatal("Script lost version binding")
	}
	if err := os.WriteFile(filepath.Join(dir, "unexpected"), []byte("change"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{status, "/v1/rules", "/v3/rules/game.exe/actions", "/v1/captures"} {
		request := ""
		if path == "/v1/captures" {
			request = `{"include_cursor":false}`
		}
		assertErrorCode(t, ruleResponse(t, s, path, request, 500), "rule_resolution_failed")
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	assertErrorCode(t, ruleResponse(t, s, "/v1/captures", `{"include_cursor":false}`, 500), "rule_resolution_failed")
}

func TestPreconditionIsStrictOnEveryAdmission(t *testing.T) {
	s, _, _, _ := installedFixture(t)
	for path, request := range map[string]string{
		"/v1/actions/invoke":            `"actionId":"game/status","inputs":{}`,
		"/v1/scripts/run":               `"capability":"game/status","inputs":{}`,
		"/v1/action-sequences/invoke":   `"ruleId":"game.exe","steps":[{"action":"game/status","inputs":{}}]`,
		"/v1/reaction-actions/register": `"durationSeconds":1,"region":{"x1":0,"y1":0,"x2":1,"y2":1},"detector":"game/status","onMatch":{"actionId":"game/target","inputs":{}}`,
	} {
		for _, invalid := range []string{`null`, `{}`, `{"id":"game.exe"}`, `{"id":"game.exe","generation":"BAD"}`, `{"id":"game.exe","generation":"` + strings.Repeat("a", 64) + `","extra":false}`, `null,"expectedRule":null`} {
			ruleResponse(t, s, path, "{"+request+`,"expectedRule":`+invalid+"}", http.StatusBadRequest)
		}
	}
}
