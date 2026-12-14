//go:build windows

package runtimeacceptance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/qoli/WindowsAgent/internal/rules"
)

func (a *agent) ruleStatus(t *testing.T, id string) rules.InstalledStatus {
	t.Helper()
	var s rules.InstalledStatus
	requireOK(t, json.Unmarshal(a.request(t, "/v1/rules/"+url.PathEscape(id)+"/status", "", http.StatusOK), &s))
	if s.RuleID != id || !s.SupportsExpectedRule || s.SchemaVersion != rules.SchemaVersion ||
		!rules.ValidDeploymentID(s.DeploymentID) || s.ActionCount != 4 || s.PublicActionCount != 4 || s.ActiveInvocations == nil {
		t.Fatal("invalid installed Rule status")
	}
	return s
}

func (a *agent) checkAdmission(t *testing.T, old, next rules.InstalledStatus, sequence string) {
	t.Helper()
	var list rules.InstallationList
	requireOK(t, json.Unmarshal(a.request(t, "/v1/rules", "", http.StatusOK), &list))
	if len(list.Rules) != 1 || list.Rules[0].Generation != next.Generation || len(list.Rules[0].ActiveInvocations) != 0 {
		t.Fatal("inconsistent Rule installation list after sequence completion")
	}
	previous := rules.Identity{ID: old.RuleID, Generation: old.Generation}
	actual := rules.Identity{ID: next.RuleID, Generation: next.Generation}
	withRule := func(input string, version rules.Identity) string {
		data, err := json.Marshal(version)
		requireOK(t, err)
		return fmt.Sprintf(`{"expectedRule":%s,%s`, data, input[1:])
	}
	for _, test := range []struct{ path, body string }{
		{invokePath, waitRequest},
		{invokePath, `{"actionId":"test/status","inputs":{}}`},
		{"/v1/scripts/run", `{"capability":"test/status","inputs":{}}`},
		{"/v1/action-sequences/invoke", sequence},
		{"/v1/reaction-actions/register", `{"durationSeconds":1,"region":{"x1":0,"y1":0,"x2":10,"y2":10},"detector":"test/status","onMatch":{"actionId":"test/wait","inputs":{}}}`},
	} {
		var conflict struct {
			Error struct {
				Code             string `json:"code"`
				RequestID        string `json:"request_id"`
				Expected, Actual rules.Identity
			}
		}
		requireOK(t, json.Unmarshal(a.request(t, test.path, withRule(test.body, previous), http.StatusConflict), &conflict))
		e := conflict.Error
		if e.Code != "rule_generation_conflict" || e.RequestID == "" || e.Expected != previous || e.Actual != actual {
			t.Fatalf("conflict lacks binding for %s", test.path)
		}
	}
	if len(a.ruleStatus(t, next.RuleID).ActiveInvocations) != 0 {
		t.Fatal("conflicting work was admitted")
	}
	var script struct {
		RuleVersion rules.Version   `json:"ruleVersion"`
		Output      json.RawMessage `json:"output"`
	}
	requireOK(t, json.Unmarshal(a.request(t, "/v1/scripts/run", withRule(`{"capability":"test/status","inputs":{}}`, actual), http.StatusOK), &script))
	if script.RuleVersion.Generation != actual.Generation || string(script.Output) != `{"ok":false}` {
		t.Fatal("matching Script did not execute the selected version")
	}
	t.Log("verified installed and in-flight versions, five stale requests rejected before admission, matching Script completed")
}
