package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/rules"
)

func testStatus(id string) rules.InstalledStatus {
	return rules.InstalledStatus{
		RuleID: id, SchemaVersion: 7, SupportsExpectedRule: true, ActiveInvocations: []rules.InvocationRef{},
		Activation: rules.Activation{Generation: strings.Repeat("a", 64), DeploymentID: strings.Repeat("1", 32),
			InstalledAt: time.Unix(100, 0).UTC(), Source: rules.Source{GitRevision: strings.Repeat("b", 40)}}}
}

func TestInspectReadOnlyAndExplicitAbsence(t *testing.T) {
	const id = "Game.exe"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RawQuery != "" {
			t.Errorf("unexpected status request %s", r.Method)
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		encode := json.NewEncoder(w)
		switch r.URL.Path {
		case "/v1/rules":
			encode.Encode(rules.InstallationList{Rules: []rules.InstalledStatus{testStatus(id)}})
		case "/v1/rules/Game.exe/status":
			encode.Encode(testStatus(id))
		case "/v1/rules/Missing.exe/status":
			w.WriteHeader(404)
			w.Write([]byte(`{"error":{"code":"rule_not_found"}}`))
		case "/v1/rules/Changed.exe/status":
			encode.Encode(testStatus(id))
		case "/v1/rules/Redirect.exe/status":
			http.Redirect(w, r, "/v1/rules", 302)
		default:
			w.WriteHeader(404)
			w.Write([]byte(`{"error":{"code":"route_not_found"}}`))
		}
	}))
	defer server.Close()
	for _, name := range []string{"", id, "Missing.exe"} {
		got, err := inspectAt(server.URL, name)
		if err != nil {
			t.Fatal(err)
		}
		if name == "Missing.exe" {
			if len(got) > 0 {
				t.Fatal(got)
			}
		} else if len(got) != 1 || got[id].Generation != testStatus(id).Generation {
			t.Fatal(got)
		}
	}
	for _, name := range []string{"OldHost.exe", "Changed.exe", "Redirect.exe", "../Unsafe.exe"} {
		if _, err := inspectAt(server.URL, name); err == nil {
			t.Fatal("treated an unsafe or unsupported response as absence", name)
		}
	}
}

func TestStatusComparison(t *testing.T) {
	const id = "CrimsonDesert.exe"
	o := options{root: t.TempDir(), id: id}
	remote := map[string]rules.InstalledStatus{}
	requireState := func(want string) comparison {
		t.Helper()
		value, err := compareWorkspaces(o, remote)
		if err != nil {
			t.Fatal(err)
		}
		row := value.(comparison)
		if row.State != want || row.RuleID != id {
			t.Fatalf("%+v, want %s", row, want)
		}
		return row
	}
	requireState("absent")
	remote[id] = testStatus(id)
	requireState("remote_only")
	root, err := filepath.Abs("../../Rules")
	if err != nil {
		t.Fatal(err)
	}
	o.root = root
	delete(remote, id)
	r := requireState("local_only")
	installed := testStatus(id)
	remote[id] = installed
	requireState("different")
	installed.Generation = r.Local.Generation
	remote[id] = installed
	requireState("matched")
}

func TestStatusArguments(t *testing.T) {
	for _, args := range [][]string{{"list", "--json"}, {"status", "Game.exe", "--json"}} {
		if _, err := parse(args); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"list", "Game.exe"}, {"status"}, {"status", "../tmp"}, {"status", "Game.exe", "--plan", "unknown"}} {
		if _, err := parse(args); err == nil {
			t.Fatal("invalid options accepted", args)
		}
	}
}
