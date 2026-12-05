package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
)

type plotRouteCaller struct {
	search        []json.RawMessage
	selected      []json.RawMessage
	routeReady    bool
	controls      []string
	closeCalls    int
	leftTabs      []string
	navigationUI  []string
	textKeys      []string
	pointer       [][2]int64
	holdMS        []int64
	navPlanCalls  int
	planSnapshots []json.RawMessage
	boundMapError error
}

func (c *plotRouteCaller) Call(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	switch id {
	case "elite-dangerous/filesystem/nav-route":
		return json.RawMessage(`{"state":"AVAILABLE"}`), nil
	case "elite-dangerous/nav-route-plan":
		c.navPlanCalls++
		if !c.routeReady {
			return nil, errors.New("ED_NAV_ROUTE_DESTINATION_MISMATCH")
		}
		if len(c.planSnapshots) > 0 {
			value := c.planSnapshots[0]
			c.planSnapshots = c.planSnapshots[1:]
			return value, nil
		}
		return plotRoutePlan("2026-08-12T00:00:00Z:178:1"), nil
	case "elite-dangerous/galaxy-map-search-text-regions":
		if len(c.search) == 0 {
			return nil, errors.New("unexpected Galaxy Map search observation")
		}
		value := c.search[0]
		c.search = c.search[1:]
		return value, nil
	case "elite-dangerous/galaxy-map-system-info-text-regions":
		if len(c.selected) == 0 {
			return nil, errors.New("unexpected Galaxy Map System observation")
		}
		value := c.selected[0]
		c.selected = c.selected[1:]
		return value, nil
	case "elite-dangerous/ui-control":
		c.controls = append(c.controls, inputs["control"].(string))
		if inputs["control"] == "OPEN_GALAXY_MAP" && c.boundMapError != nil {
			return nil, c.boundMapError
		}
		return json.RawMessage(`{"schemaVersion":1}`), nil
	case "elite-dangerous/left-panel-tab-state":
		tab := "NAVIGATION"
		if len(c.leftTabs) > 0 {
			tab = c.leftTabs[0]
			c.leftTabs = c.leftTabs[1:]
		}
		return json.RawMessage(`{"activeTab":{"state":"` + tab + `"}}`), nil
	case "elite-dangerous/navigation-galaxy-map-focus":
		focus := "GALAXY_MAP"
		if len(c.navigationUI) > 0 {
			focus = c.navigationUI[0]
			c.navigationUI = c.navigationUI[1:]
		}
		return json.RawMessage(`{"state":"` + focus + `"}`), nil
	case "elite-dangerous/cockpit-hud-presence":
		return json.RawMessage(`{"cockpitHud":{"state":"PRESENT"}}`), nil
	case "elite-dangerous/close-left-panel":
		return json.RawMessage(`{"closed":true,"commandSent":true}`), nil
	case "elite-dangerous/close-galaxy-map":
		c.closeCalls++
		return json.RawMessage(`{"schemaVersion":1,"closed":true,"commandSent":true,"observationCount":3}`), nil
	case "elite-dangerous/text-entry-key":
		c.textKeys = append(c.textKeys, inputs["key"].(string))
		return json.RawMessage(`{"schemaVersion":1}`), nil
	case "elite-dangerous/pointer-click":
		c.pointer = append(c.pointer, [2]int64{inputs["x"].(int64), inputs["y"].(int64)})
		return json.RawMessage(`{"schemaVersion":1}`), nil
	case "elite-dangerous/ui-select-hold":
		c.holdMS = append(c.holdMS, inputs["holdMs"].(int64))
		c.routeReady = true
		return json.RawMessage(`{"schemaVersion":1}`), nil
	default:
		return nil, errors.New("unexpected plot-route child Action: " + id)
	}
}

func plotRoutePlan(routeID string) json.RawMessage {
	destination := map[string]any{"name": "LHS 178", "systemAddress": 178, "starClass": "G", "starPos": []any{1, 2, 3}}
	value, _ := json.Marshal(map[string]any{
		"routeId": routeID, "jumpCount": 1, "freshness": "CURRENT",
		"origin":      map[string]any{"name": "TEST ORIGIN", "systemAddress": 100, "starClass": "K", "starPos": []any{0, 0, 0}},
		"destination": destination, "hops": []any{destination},
	})
	return value
}

func galaxyOCR(regions ...map[string]any) json.RawMessage {
	values := make([]any, 0, len(regions))
	for _, region := range regions {
		values = append(values, region)
	}
	value, _ := json.Marshal(map[string]any{"regions": values})
	return value
}

func galaxyRegion(text string, y int) map[string]any {
	return galaxyRegionAt(text, 760, y)
}

func galaxyRegionAt(text string, x, y int) map[string]any {
	return map[string]any{
		"detectionConfidence": 0.95, "recognitionConfidence": 0.96, "text": text,
		"referencePoints": []any{
			map[string]any{"x": x, "y": y}, map[string]any{"x": x + 180, "y": y},
			map[string]any{"x": x + 180, "y": y + 30}, map[string]any{"x": x, "y": y + 30},
		},
	}
}

func plotRoutePackage(t *testing.T) *Package {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "plot-route-to-system"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func TestElitePlotRouteRequiresExactSuggestionAndVerifiesNavRoute(t *testing.T) {
	absent := galaxyOCR()
	mapOnly := galaxyOCR(galaxyRegion("GALAXY MAP I REALISTIC", 50))
	withSuggestion := galaxyOCR(
		galaxyRegion("GALAXY MAP I REALISTIC", 50),
		galaxyRegion("LHS 178", 165),
		galaxyRegion("LHS 1788", 200),
	)
	withSuggestionShifted := galaxyOCR(
		galaxyRegion("GALAXY MAP I REALISTIC", 50),
		galaxyRegion("LHS 178", 166),
		galaxyRegion("LHS 1788", 201),
	)
	selected := galaxyOCR(galaxyRegion("LHS 178", 220))
	caller := &plotRouteCaller{
		search:       []json.RawMessage{absent, absent, mapOnly, absent, mapOnly, withSuggestion, withSuggestionShifted},
		selected:     []json.RawMessage{selected, selected},
		leftTabs:     []string{"ABSENT", "CONTACTS", "SYSTEM", "NAVIGATION"},
		navigationUI: []string{"LIST", "SET_FILTERS", "CLEAR_FILTERS", "SYSTEM_MAP", "UNKNOWN", "GALAXY_MAP"},
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), plotRoutePackage(t), map[string]any{"targetSystem": "LHS 178", "maxJumps": int64(1)}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(string(output), `"result":"PLOTTED"`) || !contains(string(output), `"routeId":"2026-08-12T00:00:00Z:178:1"`) {
		t.Fatalf("output=%s", output)
	}
	if !equalStrings(caller.controls, []string{"FOCUS_LEFT_PANEL", "NEXT_PANEL", "NEXT_PANEL", "LEFT", "DOWN", "DOWN", "UP", "SELECT"}) || caller.closeCalls != 1 {
		t.Fatalf("controls=%v, closeCalls=%d", caller.controls, caller.closeCalls)
	}
	wantTextKeys := make([]string, 96, 103)
	for index := range wantTextKeys {
		wantTextKeys[index] = "BACKSPACE"
	}
	wantTextKeys = append(wantTextKeys, "L", "H", "S", "SPACE", "1", "7", "8")
	if !equalStrings(caller.textKeys, wantTextKeys) {
		t.Fatalf("textKeys=%v", caller.textKeys)
	}
	if len(caller.pointer) != 2 || caller.pointer[0] != [2]int64{900, 135} || caller.pointer[1] != [2]int64{850, 181} {
		t.Fatalf("pointer=%v", caller.pointer)
	}
	if len(caller.holdMS) != 1 || caller.holdMS[0] != 1000 || caller.navPlanCalls != 2 {
		t.Fatalf("holdMS=%v navPlanCalls=%d", caller.holdMS, caller.navPlanCalls)
	}
}

func TestElitePlotRouteResumesObservedOpenMapAndStillRestoresView(t *testing.T) {
	title := galaxyRegion("GALAXYEMAPTPPREALISTIC", 50)
	emptySearch := galaxyOCR(title, galaxyRegionAt("SEARCH THE GALAXY", 700, 115))
	withSuggestion := galaxyOCR(galaxyRegion("GALAXY MAP I REALISTIC", 50), galaxyRegion("LHS 178", 165))
	selected := galaxyOCR(galaxyRegion("LHS 178", 220))
	caller := &plotRouteCaller{
		search:   []json.RawMessage{emptySearch, emptySearch, withSuggestion, withSuggestion},
		selected: []json.RawMessage{selected, selected},
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), plotRoutePackage(t), map[string]any{"targetSystem": "LHS 178", "maxJumps": int64(1)}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(string(output), `"result":"PLOTTED"`) || !contains(string(output), `"openedMap":false`) || len(caller.controls) != 0 || caller.closeCalls != 1 {
		t.Fatalf("output=%s controls=%v closeCalls=%d", output, caller.controls, caller.closeCalls)
	}
	if !equalStrings(caller.textKeys, []string{"L", "H", "S", "SPACE", "1", "7", "8"}) {
		t.Fatalf("an empty search should only type the full name: %v", caller.textKeys)
	}
}

func TestElitePlotRouteUsesExplicitBoundMapControl(t *testing.T) {
	absent := galaxyOCR()
	title := galaxyRegion("GALAXY MAP I REALISTIC", 50)
	emptyMap := galaxyOCR(title, galaxyRegionAt("SEARCH THE GALAXY", 700, 115))
	suggestion := galaxyOCR(title, galaxyRegion("LHS 178", 165))
	selected := galaxyOCR(galaxyRegion("LHS 178", 220))
	for _, tc := range []struct {
		name       string
		controlErr error
	}{
		{name: "exact route from confirmed forward cockpit"},
		{name: "unbound control", controlErr: errors.New("GalaxyMapOpen has no Keyboard binding")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &plotRouteCaller{
				search:        []json.RawMessage{absent, absent, emptyMap, emptyMap, suggestion, suggestion},
				selected:      []json.RawMessage{selected, selected},
				leftTabs:      []string{"ABSENT"},
				boundMapError: tc.controlErr,
			}
			inputs := map[string]any{"targetSystem": "LHS 178", "maxJumps": int64(1), "mapOpenMethod": "BOUND_CONTROL"}
			output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), plotRoutePackage(t), inputs, caller, &fixtureReporter{})
			if !equalStrings(caller.controls, []string{"OPEN_GALAXY_MAP"}) {
				t.Fatalf("controls=%v", caller.controls)
			}
			if tc.controlErr != nil {
				if err == nil || !contains(err.Error(), tc.controlErr.Error()) || len(caller.pointer) != 0 {
					t.Fatalf("error=%v pointer inputs=%v", err, caller.pointer)
				}
				return
			}
			if err != nil || !contains(string(output), `"result":"PLOTTED"`) || caller.closeCalls != 1 {
				t.Fatalf("output=%s error=%v closeCalls=%d", output, err, caller.closeCalls)
			}
		})
	}
}

func TestElitePlotRouteRecognizesMapWhenStarLabelOverlapsMode(t *testing.T) {
	title := galaxyRegionAt("GALAXÝ MAP REALISTIG TEST ORIGIN", 820, 28)
	region := galaxyRegionAt("REGION INNER ORION SPUR", 845, 54)
	mapOnly := galaxyOCR(title, region)
	withSuggestion := galaxyOCR(title, region, galaxyRegion("LHS 178", 165))
	selected := galaxyOCR(galaxyRegion("LHS 178", 220))
	caller := &plotRouteCaller{
		search:   []json.RawMessage{mapOnly, mapOnly, withSuggestion, withSuggestion},
		selected: []json.RawMessage{selected, selected},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), plotRoutePackage(t),
		map[string]any{"targetSystem": "LHS 178", "maxJumps": int64(1)}, caller, reporter)
	if err != nil || !contains(string(output), `"result":"PLOTTED"`) || len(caller.controls) != 0 || caller.closeCalls != 1 {
		t.Fatalf("output=%s error=%v controls=%v closeCalls=%d", output, err, caller.controls, caller.closeCalls)
	}
	if !contains(joinEventPhases(reporter.payloads), `"mapPresenceEvidence":"TITLE_WITH_REGION_LINE"`) {
		t.Fatalf("missing map evidence: %s", joinEventPhases(reporter.payloads))
	}
}

func TestElitePlotRouteRecognizesShortenedTitleWithBothMapAnchors(t *testing.T) {
	title := galaxyRegionAt("GALAX MAP REALISTIG NEIGHBOR", 820, 30)
	region := galaxyRegionAt("REGION :INNER ORION SPUR", 845, 60)
	placeholder := galaxyRegionAt("SEARCH THE GALAXY...", 700, 119)
	emptyMap := galaxyOCR(title, region, placeholder)
	suggestion := galaxyOCR(title, region, galaxyRegion("LHS 178", 165))
	selected := galaxyOCR(galaxyRegion("LHS 178", 220))
	caller := &plotRouteCaller{
		search:   []json.RawMessage{emptyMap, emptyMap, suggestion, suggestion},
		selected: []json.RawMessage{selected, selected},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), plotRoutePackage(t),
		map[string]any{"targetSystem": "LHS 178", "maxJumps": int64(1)}, caller, reporter)
	if err != nil || !contains(string(output), `"result":"PLOTTED"`) || len(caller.controls) != 0 || caller.closeCalls != 1 {
		t.Fatalf("output=%s error=%v controls=%v closeCalls=%d", output, err, caller.controls, caller.closeCalls)
	}
	if !contains(joinEventPhases(reporter.payloads), `"mapPresenceEvidence":"SHORTENED_TITLE_WITH_BOTH_MAP_ANCHORS"`) ||
		!equalStrings(caller.textKeys, []string{"L", "H", "S", "SPACE", "1", "7", "8"}) {
		t.Fatalf("phases=%s keys=%v", joinEventPhases(reporter.payloads), caller.textKeys)
	}
}

func TestElitePlotRouteRejectsAmbiguousMapText(t *testing.T) {
	title := galaxyRegionAt("GALAXÝ MAP REALISTIG TEST ORIGIN", 820, 28)
	for name, notMap := range map[string]json.RawMessage{
		"mode words without Galaxy prefix":      galaxyOCR(galaxyRegion("SEARCH MAP REALISTIC", 50)),
		"corrupted mode without a fixed anchor": galaxyOCR(title, galaxyRegion("REGION INNER ORION SPUR", 200)),
		"shortened title with only placeholder": galaxyOCR(galaxyRegionAt("GALAX MAP REALISTIG", 820, 30), galaxyRegionAt("SEARCH THE GALAXY...", 700, 119)),
		"shortened title with only region":      galaxyOCR(galaxyRegionAt("GALAX MAP REALISTIG", 820, 30), galaxyRegionAt("REGION INNER ORION SPUR", 845, 59)),
	} {
		t.Run(name, func(t *testing.T) {
			caller := &plotRouteCaller{search: []json.RawMessage{notMap, notMap, notMap, notMap, notMap, notMap, notMap, notMap}}
			_, err := (Runner{Sleep: immediateSleep}).Run(
				context.Background(), plotRoutePackage(t), map[string]any{"targetSystem": "LHS 178", "maxJumps": int64(1)}, caller, &fixtureReporter{},
			)
			if err == nil || !contains(err.Error(), "Galaxy Map presence did not reach two confirmed observations") ||
				!equalStrings(caller.controls, []string{"SELECT"}) || caller.closeCalls != 0 || len(caller.pointer) != 0 {
				t.Fatalf("error=%v controls=%v closeCalls=%d pointer=%v", err, caller.controls, caller.closeCalls, caller.pointer)
			}
		})
	}
}

func TestElitePlotRouteDoesNotSelectFromUnknownNavigationFocus(t *testing.T) {
	caller := &plotRouteCaller{
		search: []json.RawMessage{galaxyOCR(), galaxyOCR()}, navigationUI: []string{"LIST", "UNKNOWN", "LIST", "UNKNOWN", "LIST"},
	}
	_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), plotRoutePackage(t), map[string]any{"targetSystem": "LHS 178", "maxJumps": int64(1)}, caller, &fixtureReporter{})
	if err == nil || !contains(err.Error(), "did not confirm a current focus transition") || !equalStrings(caller.controls, []string{"LEFT"}) || caller.closeCalls != 0 {
		t.Fatalf("error=%v controls=%v closeCalls=%d", err, caller.controls, caller.closeCalls)
	}
}

func TestElitePlotRouteAcceptsOnlyExistingExactRouteWithoutOpeningMap(t *testing.T) {
	caller := &plotRouteCaller{routeReady: true}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), plotRoutePackage(t), map[string]any{"targetSystem": "LHS 178", "maxJumps": int64(1)}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(string(output), `"result":"EXISTING"`) || len(caller.controls) != 0 || caller.closeCalls != 0 || len(caller.pointer) != 0 || len(caller.textKeys) != 0 {
		t.Fatalf("output=%s controls=%v pointer=%v text=%v", output, caller.controls, caller.pointer, caller.textKeys)
	}
}

func TestElitePlotRouteRefreshesExistingRouteContextWithoutReplotting(t *testing.T) {
	absent := galaxyOCR()
	mapOnly := galaxyOCR(galaxyRegion("GALAXY MAP I REALISTIC", 50))
	caller := &plotRouteCaller{
		routeReady: true,
		search:     []json.RawMessage{absent, absent, mapOnly, mapOnly},
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), plotRoutePackage(t), map[string]any{
			"targetSystem": "LHS 178", "maxJumps": int64(1), "refreshExistingContext": true,
		}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(string(output), `"result":"REFRESHED"`) || !contains(string(output), `"routeId":"2026-08-12T00:00:00Z:178:1"`) {
		t.Fatalf("output=%s", output)
	}
	if !equalStrings(caller.controls, []string{"SELECT"}) || caller.closeCalls != 1 || len(caller.pointer) != 0 || len(caller.textKeys) != 0 || len(caller.holdMS) != 0 || caller.navPlanCalls != 2 {
		t.Fatalf("controls=%v pointer=%v text=%v holdMS=%v navPlanCalls=%d", caller.controls, caller.pointer, caller.textKeys, caller.holdMS, caller.navPlanCalls)
	}
}

func TestElitePlotRouteRefreshDistinguishesTimestampRewriteFromRouteMutation(t *testing.T) {
	for _, mutation := range []string{"timestamp only", "origin", "position", "star class", "hop address"} {
		t.Run(mutation, func(t *testing.T) {
			initial := plotRoutePlan("2026-08-12T00:00:00Z:178:1")
			refreshed := map[string]any{}
			if err := json.Unmarshal(plotRoutePlan("2026-08-12T00:00:05Z:178:1"), &refreshed); err != nil {
				t.Fatal(err)
			}
			switch mutation {
			case "origin":
				refreshed["origin"].(map[string]any)["name"] = "OTHER ORIGIN"
			case "position":
				refreshed["destination"].(map[string]any)["starPos"] = []any{9, 2, 3}
			case "star class":
				refreshed["destination"].(map[string]any)["starClass"] = "M"
			case "hop address":
				refreshed["hops"].([]any)[0].(map[string]any)["systemAddress"] = 999
			}
			raw, _ := json.Marshal(refreshed)
			absent := galaxyOCR()
			mapOnly := galaxyOCR(galaxyRegion("GALAXY MAP I REALISTIC", 50))
			caller := &plotRouteCaller{routeReady: true, planSnapshots: []json.RawMessage{initial, raw}, search: []json.RawMessage{absent, absent, mapOnly, mapOnly}}
			output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), plotRoutePackage(t), map[string]any{
				"targetSystem": "LHS 178", "maxJumps": int64(1), "refreshExistingContext": true,
			}, caller, &fixtureReporter{})
			if mutation == "timestamp only" {
				if err != nil || !contains(string(output), `"routeId":"2026-08-12T00:00:00Z:178:1"`) || !contains(string(output), `"currentRouteId":"2026-08-12T00:00:05Z:178:1"`) {
					t.Fatalf("output=%s error=%v", output, err)
				}
			} else if err == nil || !contains(err.Error(), "NavRoute contents changed") {
				t.Fatalf("mutated route accepted: output=%s error=%v", output, err)
			}
		})
	}
}

func TestElitePlotRouteRejectsPartialSuggestionAndClosesOwnedMap(t *testing.T) {
	absent := galaxyOCR()
	mapOnly := galaxyOCR(galaxyRegion("GALAXY MAP I REALISTIC", 50))
	partial := galaxyOCR(galaxyRegion("GALAXY MAP I REALISTIC", 50), galaxyRegion("LHS 1788", 165))
	caller := &plotRouteCaller{search: []json.RawMessage{absent, absent, mapOnly, mapOnly, partial, partial, partial, partial, partial, partial}}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), plotRoutePackage(t), map[string]any{"targetSystem": "LHS 178", "maxJumps": int64(1)}, caller, &fixtureReporter{},
	)
	if err == nil || !contains(err.Error(), "complete exact System suggestion") {
		t.Fatalf("error=%v", err)
	}
	if !equalStrings(caller.controls, []string{"SELECT"}) || caller.closeCalls != 1 || len(caller.holdMS) != 0 {
		t.Fatalf("controls=%v holdMS=%v", caller.controls, caller.holdMS)
	}
}

type closeGalaxyMapCaller struct {
	focusFrames     []int
	defaultFocus    int
	staleStatus     bool
	cockpitAt       []string
	clicks          [][2]int64
	panelTab        string
	closePanelCalls int
	hudReadsOnPanel int
	panelReads      int
}

func (c *closeGalaxyMapCaller) Call(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	switch id {
	case "elite-dangerous/filesystem/status":
		focus := c.defaultFocus
		if len(c.focusFrames) > 0 {
			focus = c.focusFrames[0]
			c.focusFrames = c.focusFrames[1:]
		}
		freshness := "CURRENT"
		if c.staleStatus {
			freshness = "STALE"
		}
		return json.Marshal(map[string]any{
			"state": "AVAILABLE", "freshness": freshness,
			"data":   map[string]any{"GuiFocus": focus},
			"source": map[string]any{"sourceTimestamp": "2026-08-12T00:00:00Z"},
		})
	case "elite-dangerous/cockpit-hud-presence":
		if c.panelTab == "NAVIGATION" {
			c.hudReadsOnPanel++
		}
		if len(c.cockpitAt) == 0 {
			return json.RawMessage(`{"cockpitHud":{"state":"UNKNOWN"}}`), nil
		}
		capturedAt := c.cockpitAt[0]
		c.cockpitAt = c.cockpitAt[1:]
		if capturedAt == "" {
			return json.RawMessage(`{"cockpitHud":{"state":"UNKNOWN"}}`), nil
		}
		return json.RawMessage(`{"cockpitHud":{"state":"PRESENT"},"profile":{"capturedAt":"` + capturedAt + `"}}`), nil
	case "elite-dangerous/left-panel-tab-state":
		c.panelReads++
		if c.panelTab == "" {
			return json.RawMessage(`{"activeTab":{"state":"ABSENT"}}`), nil
		}
		return json.RawMessage(`{"activeTab":{"state":"` + c.panelTab + `"}}`), nil
	case "elite-dangerous/close-left-panel":
		c.closePanelCalls++
		c.panelTab = "ABSENT"
		return json.RawMessage(`{"closed":true,"commandSent":true}`), nil
	case "elite-dangerous/pointer-click":
		c.clicks = append(c.clicks, [2]int64{inputs["x"].(int64), inputs["y"].(int64)})
		return json.RawMessage(`{"schemaVersion":1}`), nil
	default:
		return nil, errors.New("unexpected close-galaxy-map child Action: " + id)
	}
}

func TestEliteCloseGalaxyMapUsesOwnedExitAndDistinctCockpitFrames(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "close-galaxy-map"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	caller := &closeGalaxyMapCaller{focusFrames: []int{6, 6}, cockpitAt: []string{"a", "a", "b"}}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, map[string]any{}, caller, &fixtureReporter{})
	if err != nil || len(caller.clicks) != 1 || caller.clicks[0] != [2]int64{98, 1005} ||
		!contains(string(output), `"initialGuiFocus":6`) || !contains(string(output), `"observationCount":5`) {
		t.Fatalf("output=%s error=%v clicks=%v", output, err, caller.clicks)
	}
	caller = &closeGalaxyMapCaller{focusFrames: []int{6, 2}, cockpitAt: []string{"a", "b"}, panelTab: "NAVIGATION"}
	output, err = (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, map[string]any{}, caller, &fixtureReporter{})
	if err != nil || len(caller.clicks) != 1 || caller.closePanelCalls != 1 || caller.hudReadsOnPanel != 0 || !contains(string(output), `"navigationReturned":true`) {
		t.Fatalf("output=%s error=%v clicks=%v panel calls=%d", output, err, caller.clicks, caller.closePanelCalls)
	}
	caller = &closeGalaxyMapCaller{focusFrames: []int{6}, cockpitAt: []string{"a", "b"}, panelTab: "SYSTEM"}
	output, err = (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, map[string]any{}, caller, &fixtureReporter{})
	if err != nil || len(caller.clicks) != 1 || caller.panelReads != 0 || caller.closePanelCalls != 0 || !contains(string(output), `"closed":true`) {
		t.Fatalf("output=%s error=%v clicks=%v panel reads=%d", output, err, caller.clicks, caller.panelReads)
	}
	for _, tc := range []struct {
		name      string
		cockpitAt []string
		succeeds  bool
		focus     int
		stale     bool
	}{
		{name: "already in cockpit", cockpitAt: []string{"a", "b"}, succeeds: true},
		{name: "ambiguous map and cockpit", cockpitAt: []string{"a", "a"}},
		{name: "system map", cockpitAt: []string{"a", "b"}, focus: 7},
		{name: "stale Galaxy Map focus", cockpitAt: []string{"a", "b"}, focus: 6, stale: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &closeGalaxyMapCaller{cockpitAt: tc.cockpitAt, defaultFocus: tc.focus, staleStatus: tc.stale}
			output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, map[string]any{}, caller, &fixtureReporter{})
			if (err == nil) != tc.succeeds || len(caller.clicks) != 0 || (tc.succeeds && !contains(string(output), `"commandSent":false`)) {
				t.Fatalf("output=%s error=%v clicks=%v", output, err, caller.clicks)
			}
		})
	}
}
