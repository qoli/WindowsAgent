package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type restoreSingleHopCaller struct {
	statuses            []json.RawMessage
	statusIndex         int
	statusError         error
	wrongOrigin         bool
	changedRoute        bool
	snapshotUpdated     bool
	planCalls           int
	controls            int
	refreshes           int
	mapOpenMethod       string
	failAfterActivation bool
}

func restoreRouteStatus(name string, address int, timestamp string) json.RawMessage {
	data := map[string]any{}
	if name != "" {
		data["Destination"] = map[string]any{"Name": name, "System": address}
	}
	value, _ := json.Marshal(map[string]any{
		"state": "AVAILABLE", "freshness": "CURRENT", "data": data,
		"source": map[string]any{"sourceTimestamp": timestamp},
	})
	return value
}

func staleRouteStatus(name string, address int, timestamp string) json.RawMessage {
	return json.RawMessage(strings.Replace(string(restoreRouteStatus(name, address, timestamp)), `"CURRENT"`, `"STALE"`, 1))
}

func (c *restoreSingleHopCaller) Call(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	switch id {
	case "elite-dangerous/filesystem/nav-route":
		return json.RawMessage(`{}`), nil
	case "elite-dangerous/nav-route-plan":
		if inputs["expectedDestinationSystem"] != "TEST DESTINATION" || inputs["maxJumps"] != int64(1) {
			return nil, errors.New("unexpected route preflight")
		}
		c.planCalls++
		routeID := "test-route:1"
		if (c.changedRoute || c.snapshotUpdated) && c.planCalls > 1 {
			routeID = "changed-route:1"
		}
		address := 200
		if c.changedRoute && c.planCalls > 1 {
			address = 201
		}
		destination := map[string]any{"name": "TEST DESTINATION", "systemAddress": address}
		return json.Marshal(map[string]any{
			"routeId": routeID, "origin": map[string]any{"name": "TEST ORIGIN", "systemAddress": 100},
			"destination": destination, "jumpCount": 1, "hops": []any{destination},
		})
	case "elite-dangerous/filesystem/status":
		if c.failAfterActivation && c.controls > 0 {
			return nil, errors.New("STATUS_READ_FAILED_AFTER_ACTIVATION")
		}
		if c.statusError != nil {
			return nil, c.statusError
		}
		if c.statusIndex >= len(c.statuses) {
			return nil, errors.New("unexpected status observation")
		}
		status := c.statuses[c.statusIndex]
		c.statusIndex++
		return status, nil
	case "elite-dangerous/filesystem/journal-navigation-tail":
		origin := "TEST ORIGIN"
		if c.wrongOrigin {
			origin = "OTHER SYSTEM"
		}
		return json.Marshal(map[string]any{"events": []any{map[string]any{
			"event": "Location", "timestamp": "2026-01-01T00:00:00Z", "StarSystem": origin, "SystemAddress": 100,
		}}})
	case "elite-dangerous/ui-control":
		if inputs["control"] != "TARGET_NEXT_ROUTE_SYSTEM" {
			return nil, errors.New("unexpected target control")
		}
		c.controls++
		return json.RawMessage(`{}`), nil
	case "elite-dangerous/plot-route-to-system":
		if inputs["targetSystem"] != "TEST DESTINATION" || inputs["maxJumps"] != int64(1) || inputs["refreshExistingContext"] != true {
			return nil, errors.New("unexpected context refresh")
		}
		c.refreshes++
		c.mapOpenMethod, _ = inputs["mapOpenMethod"].(string)
		return json.RawMessage(`{"result":"REFRESHED","routeId":"test-route:1"}`), nil
	default:
		return nil, errors.New("unexpected route-restoration child: " + id)
	}
}

func loadRestoreSingleHopPackage(t *testing.T) *Package {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "restore-single-hop-route-target"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func runRestoreSingleHop(t *testing.T, caller *restoreSingleHopCaller) (json.RawMessage, error) {
	t.Helper()
	return (Runner{Sleep: immediateSleep}).Run(context.Background(), loadRestoreSingleHopPackage(t), map[string]any{"targetSystem": "TEST DESTINATION"}, caller, &fixtureReporter{})
}

func TestEliteRestoreSingleHopConfirmsExistingTargetWithoutInput(t *testing.T) {
	caller := &restoreSingleHopCaller{statuses: []json.RawMessage{restoreRouteStatus("TEST DESTINATION", 200, "2026-01-01T00:00:00Z")}}
	output, err := runRestoreSingleHop(t, caller)
	if err != nil || !contains(string(output), `"result":"EXISTING"`) || caller.controls != 0 || caller.planCalls != 2 {
		t.Fatalf("output=%s error=%v controls=%d planCalls=%d", output, err, caller.controls, caller.planCalls)
	}
}

func TestEliteRestoreSingleHopAcceptsOlderExactStatusFromProvenOrigin(t *testing.T) {
	caller := &restoreSingleHopCaller{statuses: []json.RawMessage{staleRouteStatus("TEST DESTINATION", 200, "2026-01-01T00:00:04Z")}}
	output, err := runRestoreSingleHop(t, caller)
	if err != nil || !contains(string(output), `"result":"EXISTING"`) || !contains(string(output), `"statusFreshness":"STALE"`) || caller.controls != 0 {
		t.Fatalf("output=%s error=%v controls=%d", output, err, caller.controls)
	}
}

func TestEliteRestoreSingleHopReselectsWhenStatusPredatesOriginAndWaitsForNewEvidence(t *testing.T) {
	caller := &restoreSingleHopCaller{statuses: []json.RawMessage{
		staleRouteStatus("TEST DESTINATION", 200, "2025-12-31T23:58:00Z"),
		staleRouteStatus("TEST DESTINATION", 200, "2025-12-31T23:58:00Z"),
		restoreRouteStatus("TEST DESTINATION", 200, "2026-01-01T00:01:00Z"),
	}}
	output, err := runRestoreSingleHop(t, caller)
	if err != nil || !contains(string(output), `"result":"RESTORED"`) || !contains(string(output), `"statusFreshness":"CURRENT"`) || caller.controls != 1 || caller.statusIndex != 3 {
		t.Fatalf("output=%s error=%v controls=%d statusIndex=%d", output, err, caller.controls, caller.statusIndex)
	}
}

func TestEliteRestoreSingleHopRetainsFrozenAndCurrentSnapshotIdentities(t *testing.T) {
	caller := &restoreSingleHopCaller{statuses: []json.RawMessage{restoreRouteStatus("TEST DESTINATION", 200, "2026-01-01T00:00:00Z")}, snapshotUpdated: true}
	output, err := runRestoreSingleHop(t, caller)
	if err != nil || !contains(string(output), `"routeId":"test-route:1"`) || !contains(string(output), `"currentRouteId":"changed-route:1"`) || caller.controls != 0 {
		t.Fatalf("output=%s error=%v controls=%d", output, err, caller.controls)
	}
}

func TestEliteRestoreSingleHopRequiresNewExactStatusAfterActivation(t *testing.T) {
	caller := &restoreSingleHopCaller{statuses: []json.RawMessage{
		restoreRouteStatus("", 0, "2026-01-01T00:00:00Z"),
		restoreRouteStatus("TEST DESTINATION", 200, "2026-01-01T00:00:00Z"),
		restoreRouteStatus("TEST DESTINATION", 200, "2026-01-01T00:00:05Z"),
	}}
	output, err := runRestoreSingleHop(t, caller)
	if err != nil || !contains(string(output), `"result":"RESTORED"`) || caller.controls != 1 || caller.statusIndex != 3 || caller.refreshes != 0 {
		t.Fatalf("output=%s error=%v controls=%d statuses=%d refreshes=%d", output, err, caller.controls, caller.statusIndex, caller.refreshes)
	}
}

func TestEliteRestoreSingleHopRefreshesOnlyAfterFiveAbsentDestinations(t *testing.T) {
	caller := &restoreSingleHopCaller{}
	for range 7 {
		caller.statuses = append(caller.statuses, restoreRouteStatus("", 0, "2026-01-01T00:00:00Z"))
	}
	caller.statuses = append(caller.statuses, restoreRouteStatus("TEST DESTINATION", 200, "2026-01-01T00:00:10Z"))
	output, err := runRestoreSingleHop(t, caller)
	if err != nil || !contains(string(output), `"contextRefreshed":true`) || caller.controls != 2 || caller.refreshes != 1 {
		t.Fatalf("output=%s error=%v controls=%d refreshes=%d", output, err, caller.controls, caller.refreshes)
	}
}

func TestEliteRestoreSingleHopAcceptsCurrentDestinationFromBoundMapRefresh(t *testing.T) {
	caller := &restoreSingleHopCaller{}
	for range 6 {
		caller.statuses = append(caller.statuses, restoreRouteStatus("", 0, "2026-01-01T00:00:00Z"))
	}
	caller.statuses = append(caller.statuses, restoreRouteStatus("TEST DESTINATION", 200, "2026-01-01T00:00:10Z"))
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadRestoreSingleHopPackage(t), map[string]any{"targetSystem": "TEST DESTINATION", "mapOpenMethod": "BOUND_CONTROL"}, caller, &fixtureReporter{})
	if err != nil || !contains(string(output), `"contextRefreshed":true`) || caller.controls != 1 || caller.refreshes != 1 || caller.mapOpenMethod != "BOUND_CONTROL" {
		t.Fatalf("output=%s error=%v controls=%d refreshes=%d method=%s", output, err, caller.controls, caller.refreshes, caller.mapOpenMethod)
	}
}

func TestEliteRestoreSingleHopRejectsUnprovenOrContradictoryState(t *testing.T) {
	for _, test := range []struct {
		name   string
		caller restoreSingleHopCaller
		want   string
	}{
		{"other destination", restoreSingleHopCaller{statuses: []json.RawMessage{restoreRouteStatus("OTHER TARGET", 999, "2026-01-01T00:00:00Z")}}, "not the exact single-hop"},
		{"wrong origin", restoreSingleHopCaller{statuses: []json.RawMessage{restoreRouteStatus("", 0, "2026-01-01T00:00:00Z")}, wrongOrigin: true}, "does not match"},
		{"infrastructure error", restoreSingleHopCaller{statusError: errors.New("STATUS_READ_FAILED")}, "STATUS_READ_FAILED"},
		{"absent status", restoreSingleHopCaller{statuses: []json.RawMessage{json.RawMessage(`{"state":"ABSENT","freshness":"UNKNOWN","data":null}`)}}, "requires AVAILABLE"},
		{"route mutation", restoreSingleHopCaller{statuses: []json.RawMessage{restoreRouteStatus("TEST DESTINATION", 200, "2026-01-01T00:00:00Z")}, changedRoute: true}, "route changed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := runRestoreSingleHop(t, &test.caller)
			if err == nil || !contains(err.Error(), test.want) || test.caller.controls != 0 || test.caller.refreshes != 0 {
				t.Fatalf("error=%v controls=%d refreshes=%d", err, test.caller.controls, test.caller.refreshes)
			}
		})
	}
}

func TestEliteRestoreSingleHopStopsAfterSecondUnconfirmedActivation(t *testing.T) {
	caller := &restoreSingleHopCaller{}
	for range 12 {
		caller.statuses = append(caller.statuses, restoreRouteStatus("", 0, "2026-01-01T00:00:00Z"))
	}
	_, err := runRestoreSingleHop(t, caller)
	if err == nil || !contains(err.Error(), "after two declared activation attempts") || caller.controls != 2 || caller.refreshes != 1 {
		t.Fatalf("error=%v controls=%d refreshes=%d", err, caller.controls, caller.refreshes)
	}
}

func TestEliteRestoreSingleHopDoesNotRefreshAfterPostInputContradictionOrInfrastructureFailure(t *testing.T) {
	for _, infrastructure := range []bool{false, true} {
		caller := &restoreSingleHopCaller{statuses: []json.RawMessage{
			restoreRouteStatus("", 0, "2026-01-01T00:00:00Z"),
			restoreRouteStatus("OTHER TARGET", 999, "2026-01-01T00:00:05Z"),
		}, failAfterActivation: infrastructure}
		_, err := runRestoreSingleHop(t, caller)
		if err == nil || caller.controls != 1 || caller.refreshes != 0 {
			t.Fatalf("infrastructure=%v error=%v controls=%d refreshes=%d", infrastructure, err, caller.controls, caller.refreshes)
		}
	}
}

func TestEliteRestoreSingleHopCancellationStopsBeforeFurtherStatusOrTargetInput(t *testing.T) {
	caller := &restoreSingleHopCaller{statuses: []json.RawMessage{restoreRouteStatus("", 0, "2026-01-01T00:00:00Z")}}
	_, err := (Runner{Sleep: func(context.Context, time.Duration) error { return context.Canceled }}).Run(
		context.Background(), loadRestoreSingleHopPackage(t), map[string]any{"targetSystem": "TEST DESTINATION"}, caller, &fixtureReporter{},
	)
	if !errors.Is(err, context.Canceled) || caller.controls != 1 || caller.statusIndex != 1 || caller.refreshes != 0 {
		t.Fatalf("error=%v controls=%d statuses=%d refreshes=%d", err, caller.controls, caller.statusIndex, caller.refreshes)
	}
}
