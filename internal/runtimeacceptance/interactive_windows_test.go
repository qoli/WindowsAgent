//go:build windows

package runtimeacceptance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/actionsequence"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/invocation"
	"github.com/qoli/WindowsAgent/internal/rules"
	"golang.org/x/sys/windows"
)

func TestInteractiveRuntime(t *testing.T) {
	if os.Getenv(helperEnv) == "1" {
		executionHelper(t)
		return
	}
	if *foregroundEXE == "" {
		t.Skip("specify -interactive-foreground in a signed-in desktop session")
	}
	var session uint32
	requireOK(t, windows.ProcessIdToSessionId(uint32(os.Getpid()), &session))
	if session == 0 {
		t.Fatal("interactive Windows session required")
	}
	start, err := foreground.Snapshot()
	requireOK(t, err)
	if !strings.EqualFold(start.ExecutableName, *foregroundEXE) {
		t.Fatal("foreground executable differs from the requested fixture owner")
	}
	owner := foreground.IdentityOf(start)
	f := newFixture(t, "windows-capture-agent.exe", "windows-wgc-worker.exe", "windows-observation-job.exe",
		"windows-observer.exe", "windows-observation-script-runner.exe")
	rule, source := f.seedRule(t, start.ExecutableName)
	writer := f.startEvents(t, "3", "0")
	proxy := f.proxy(t)
	a := f.startAgent(t, proxy, "first")

	a.verifyRuntimeCatalog(t, start.ExecutableName)
	a.verifyBindingScope(t, start.ExecutableName)
	firstStatus := a.ruleStatus(t, start.ExecutableName)
	if len(firstStatus.ActiveInvocations) != 0 {
		t.Fatal("unexpected work before admission")
	}
	original := a.invoke(t, invokePath, waitRequest, http.StatusAccepted)
	initial, _ := a.verify(t, original, invocation.StateCompleted)
	if proxy.completions.Load() != 1 || string(initial.Output) != `{"ok":true}` {
		t.Fatal("lost terminal acknowledgement caused duplicate work or data loss")
	}
	t.Log("reconciled lost HTTP 201")

	current, gate := a.startPaused(t, proxy, "action.ready", invokePath, waitRequest)
	other := f.launch(t, "windows-capture-agent.exe", "--listen", loopback(t), "--event-api-url", proxy.url,
		"--data-dir", f.root, "--log-file", filepath.Join(f.root, "competing.log"))
	select {
	case <-other.done:
		log, err := os.ReadFile(filepath.Join(f.root, "competing.log"))
		requireOK(t, err)
		if other.err == nil || !bytes.Contains(log, []byte(invocation.ErrJournalOwned.Error())) {
			t.Fatal("second owner was not rejected by the journal lease")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second owner did not exit")
	}
	a.request(t, current.Stop.URL, "{}", http.StatusAccepted)
	gate.release()
	a.verify(t, current, invocation.StateCancelled)
	t.Log("second owner rejected and running operation cancelled")
	a.verifyExecutionStop(t, proxy)

	finite := a.invoke(t, invokePath, `{"actionId":"test/status","inputs":{}}`, http.StatusOK)
	if finite.State != invocation.StateCompleted || finite.Runtime != rules.ObservationRuntimeV1 || finite.Watch != nil ||
		string(finite.Output) != `{"ok":true}` || len(finite.RuleVersion.PackageSHA256) != 64 {
		t.Fatal("finite Observation Job contract mismatch")
	}
	sequence := fmt.Sprintf(`{"ruleId":%q,"steps":[{"action":"test/wait","inputs":{}},{"action":"test/status","inputs":{}}]}`, start.ExecutableName)
	const sequencePath = "/v1/action-sequences/invoke"
	seq, gate := a.startPaused(t, proxy, actionsequence.EventStepStarted, sequencePath, sequence)
	write(t, source, strings.Replace(constant, "True", "False", 1))
	f.publishRule(t, start.ExecutableName)
	nextStatus := a.ruleStatus(t, start.ExecutableName)
	if nextStatus.Generation == firstStatus.Generation || seq.RuleVersion.Generation != firstStatus.Generation ||
		len(nextStatus.ActiveInvocations) != 1 || nextStatus.ActiveInvocations[0] != (rules.InvocationRef{InvocationID: seq.InvocationID, Generation: firstStatus.Generation}) {
		t.Fatal("status did not distinguish the current installation and the pinned sequence")
	}
	gate.release()
	_, events := a.verify(t, seq, invocation.StateCompleted)
	found := false
	for _, event := range events {
		if event.Type == actionsequence.EventChildOutput {
			var out actionsequence.ChildOutputEvent
			requireOK(t, json.Unmarshal(event.Payload, &out))
			if out.Step == 2 && string(out.Output) == `{"ok":true}` {
				found = true
			}
		}
	}
	updated := a.invoke(t, invokePath, `{"actionId":"test/status","inputs":{}}`, http.StatusOK)
	if !found || string(updated.Output) != `{"ok":false}` || updated.RuleVersion.Generation == seq.RuleVersion.Generation {
		t.Fatal("sequence mixed package generations")
	}
	a.checkAdmission(t, firstStatus, nextStatus, sequence)
	seq, gate = a.startPaused(t, proxy, actionsequence.EventStepStarted, sequencePath, sequence)
	write(t, rule, strings.Replace(descriptor, `["test/wait","test/status"]`, `["test/wait"]`, 1))
	f.publishRule(t, start.ExecutableName)
	gate.release()
	failed, events := a.verify(t, seq, invocation.StateFailed)
	if !strings.Contains(failed.Error, "not allowed") {
		t.Fatal("expected explicit revocation failure")
	}
	for _, event := range events {
		if event.Type == actionsequence.EventStepStarted {
			var step actionsequence.StepStartedEvent
			requireOK(t, json.Unmarshal(event.Payload, &step))
			if step.Step != 1 {
				t.Fatal("revoked step reached dispatch")
			}
		}
	}
	t.Log("Observation Job, pinned package replacement and live eligibility verified")

	pending, gate := a.startPaused(t, proxy, "action.ready", invokePath, waitRequest)
	a.stop(t)
	gate.release()
	writer.stop(t)
	writer = f.startEvents(t, "3", "0")
	a = f.startAgent(t, proxy, "recovered")
	recovered, _ := a.verify(t, pending, invocation.StateFailed)
	if recovered.ErrorCode != "ABORTED_BY_AGENT_RESTART" {
		t.Fatal("interruption misclassified")
	}
	historical, _ := a.verify(t, original, invocation.StateCompleted)
	if !reflect.DeepEqual(initial, historical) {
		t.Fatal("status changed after restart")
	}
	a.stop(t)
	writer.stop(t)
	f.startEvents(t, "3", "0")
	a = f.startAgent(t, proxy, "again")
	again, _ := a.verify(t, pending, invocation.StateFailed)
	if !reflect.DeepEqual(recovered, again) {
		t.Fatal("second restart changed receipt")
	}
	end, err := foreground.Snapshot()
	requireOK(t, err)
	if !owner.Matches(end) {
		t.Fatal("foreground identity changed during desktop acceptance")
	}
	t.Log("two restarts preserved history and produced exactly one interruption failure")
}
