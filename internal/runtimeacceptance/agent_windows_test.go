//go:build windows

package runtimeacceptance

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/invocation"
)

type agent struct {
	*fixture
	*process
	origin string
}

func (f *fixture) startAgent(t *testing.T, proxy *faultProxy, name string) *agent {
	t.Helper()
	addr := loopback(t)
	p := f.launch(t, "windows-capture-agent.exe", "--listen", addr, "--event-api-url", proxy.url,
		"--data-dir", f.root, "--frontier-bindings-root", filepath.Join(f.root, "fixture-bindings"), "--log-file", filepath.Join(f.root, name+".log"))
	f.ready(t, p, addr)
	return &agent{f, p, "http://" + addr}
}

func (a *agent) request(t *testing.T, path, body string, status int) []byte {
	t.Helper()
	method := http.MethodGet
	if body != "" {
		method = http.MethodPost
	}
	req, err := http.NewRequest(method, a.origin+path, strings.NewReader(body))
	requireOK(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.http.Do(req)
	requireOK(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	requireOK(t, err)
	if resp.StatusCode != status {
		t.Fatalf("%s %s returned HTTP %d, want %d", method, path, resp.StatusCode, status)
	}
	return data
}

func (a *agent) invoke(t *testing.T, path, body string, status int) invocation.Invocation {
	t.Helper()
	var v invocation.Invocation
	requireOK(t, json.Unmarshal(a.request(t, path, body, status), &v))
	if v.InvocationID == "" || v.Runtime == "" || (v.RuleID != "" && (v.RuleVersion == nil || len(v.RuleVersion.Generation) != 64)) {
		t.Fatal("missing invocation provenance")
	}
	return v
}

const waitRequest = `{"actionId":"test/wait","inputs":{}}`
const invokePath = "/v1/actions/invoke"
const statusPath = "/v1/action-invocations/"

func (a *agent) startPaused(t *testing.T, p *faultProxy, kind, path, body string) (invocation.Invocation, *barrier) {
	t.Helper()
	b := p.pause(t, kind)
	v := a.invoke(t, path, body, http.StatusAccepted)
	if v.Watch == nil || v.Stop == nil || v.State != invocation.StateRunning {
		t.Fatal("expected interruptible invocation")
	}
	b.wait(t, v.InvocationID)
	return v, b
}

func readEvents(t *testing.T, raw []byte, id string) []eventstream.Event {
	t.Helper()
	var events []eventstream.Event
	for _, line := range bytes.Split(raw, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var event eventstream.Event
		requireOK(t, json.Unmarshal(line, &event))
		if event.CorrelationID != id {
			continue
		}
		if event.SessionID != id || event.Stream != invocation.StreamName {
			t.Fatal("event identity mismatch")
		}
		events = append(events, event)
	}
	return events
}

// Compare three independent views, including the actual files written by
// the Event Stream process. The first legacy segment always precedes the
// fixed-width numbered segments.
func (a *agent) verify(t *testing.T, v invocation.Invocation, state string) (invocation.Invocation, []eventstream.Event) {
	t.Helper()
	id := v.InvocationID
	if v.Watch == nil {
		t.Fatal("missing watch")
	}
	watched := readEvents(t, a.request(t, v.Watch.URL, "", http.StatusOK), id)
	status := a.invoke(t, statusPath+id, "", http.StatusOK)
	if status.InvocationID != id || status.State != state || status.Stop != nil || !reflect.DeepEqual(status.RuleVersion, v.RuleVersion) {
		t.Fatalf("unexpected final state %s (%s)", status.State, status.ErrorCode)
	}
	dir := filepath.Join(a.root, "events")
	paths, err := filepath.Glob(filepath.Join(dir, "events-*.jsonl"))
	requireOK(t, err)
	var disk []eventstream.Event
	for _, path := range append([]string{filepath.Join(dir, eventstream.JournalFilename)}, paths...) {
		data, err := os.ReadFile(path)
		requireOK(t, err)
		disk = append(disk, readEvents(t, data, id)...)
	}
	if len(disk) < 2 || !reflect.DeepEqual(watched, disk) || disk[0].Type != "action.started" || v.Watch.AfterCursor+1 != disk[0].Sequence {
		t.Fatal("watch and journal differ")
	}
	terminals := 0
	for i, event := range disk {
		if i > 0 && (event.Sequence <= disk[i-1].Sequence || event.CausationID != disk[i-1].EventID) {
			t.Fatal("broken causal chain")
		}
		switch event.Type {
		case "action.completed", "action.failed", "action.cancelled":
			terminals++
		}
	}
	var payload struct {
		State            string
		Output           json.RawMessage
		Error, ErrorCode string
	}
	last := disk[len(disk)-1]
	requireOK(t, json.Unmarshal(last.Payload, &payload))
	if terminals != 1 || last.Type != "action."+strings.ToLower(state) || payload.State != status.State ||
		!bytes.Equal(payload.Output, status.Output) || payload.Error != status.Error || payload.ErrorCode != status.ErrorCode {
		t.Fatal("terminal receipt and status differ")
	}
	t.Logf("%s %s %s cursor=%d, single terminal agrees with watch, status and disk", id, v.Runtime, state, last.Sequence)
	return status, disk
}

func (a *agent) verifyRuntimeCatalog(t *testing.T, rule string) {
	t.Helper()
	var catalog struct {
		Actions []struct {
			ID         string
			Invocation struct {
				Mode      string
				ActionAPI bool
				ScriptAPI bool
			}
		}
	}
	requireOK(t, json.Unmarshal(a.request(t, "/v3/rules/"+url.PathEscape(rule)+"/actions", "", http.StatusOK), &catalog))
	var result struct{ Error struct{ Code string } }
	requireOK(t, json.Unmarshal(a.request(t, invokePath, `{"actionId":"test/external","inputs":{}}`, http.StatusUnprocessableEntity), &result))
	if result.Error.Code != "action_runtime_external" {
		t.Errorf("external invocation error=%q", result.Error.Code)
	}
	requireOK(t, json.Unmarshal(a.request(t, invokePath, `{"actionId":"test/unknown","inputs":{}}`, http.StatusUnprocessableEntity), &result))
	if result.Error.Code != "action_runtime_unsupported" {
		t.Errorf("unknown runtime invocation error=%q", result.Error.Code)
	}
	if len(catalog.Actions) != 4 {
		t.Fatalf("expected four catalog entries, got %d", len(catalog.Actions))
	}
	for _, action := range catalog.Actions {
		mode := "agent"
		if action.ID == "test/external" {
			mode = "external"
		} else if action.ID == "test/unknown" {
			mode = "unsupported"
		}
		if action.Invocation.Mode != mode || action.Invocation.ActionAPI != (mode == "agent") || action.Invocation.ScriptAPI != (action.ID == "test/status") {
			t.Errorf("unexpected catalog entry: %s %+v", action.ID, action.Invocation)
		}
	}
	t.Log("catalog and HTTP 422 reject external and unregistered runtimes")
}
