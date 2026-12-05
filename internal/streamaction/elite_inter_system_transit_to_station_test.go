package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

type interSystemTransitCaller struct {
	hyperspaceStates     []string
	hyperspaceIndex      int
	throttles            []int64
	calls                []string
	systemLocks          int
	hudCalls             int
	targetCalls          int
	alignProfiles        []string
	jumpStartModes       []string
	jumpTargetLocks      []bool
	failJump             bool
	failRouteTarget      bool
	journalCalls         int
	journalArrival       bool
	resumeJournal        bool
	dockedJournalEvents  []any
	hyperspaceControls   int
	occlusionStates      []string
	occlusionIndex       int
	occlusionEscapes     int
	failArrivalClearance bool
	docked               bool
	dockedStatusStale    bool
	dockedMenuFrames     []dockedTransitMenuFrame
	dockedGuiFocus       int
	departed             bool
	failPlot             bool
	failClose            bool
	departureError       error
	queueRecoveryAddress int64
	plotMapOpenMethod    string
	mapOpenMethod        string
	wrongOrigin          bool
	changedHop           bool
	dockingInputs        map[string]any
}

type dockedTransitMenuFrame struct {
	artifact string
	labels   []string
}

const interSystemInitialRouteID = "2026-08-12T00:00:00Z:123:1"
const interSystemDepartedRouteID = "2026-08-12T00:00:01Z:123:1"

func (c *interSystemTransitCaller) Call(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	c.calls = append(c.calls, id)
	switch id {
	case "elite-dangerous/filesystem/status":
		flags := 0
		if c.docked && !c.departed {
			flags = 1
		}
		freshness := "CURRENT"
		if c.dockedStatusStale {
			freshness = "STALE"
		}
		return json.Marshal(map[string]any{"state": "AVAILABLE", "freshness": freshness, "data": map[string]any{"Flags": flags, "GuiFocus": c.dockedGuiFocus}})
	case "elite-dangerous/docked-cockpit-menu-text-regions":
		if len(c.dockedMenuFrames) == 0 {
			return nil, errors.New("unexpected docked cockpit OCR observation")
		}
		frame := c.dockedMenuFrames[0]
		c.dockedMenuFrames = c.dockedMenuFrames[1:]
		var raw map[string]any
		if err := json.Unmarshal(dockedMenuOCR(frame.labels...), &raw); err != nil {
			return nil, err
		}
		raw["evidence"] = map[string]any{"artifactId": frame.artifact, "capturedAt": "2026-08-12T00:00:02Z"}
		return json.Marshal(raw)
	case "elite-dangerous/plot-route-to-system":
		if inputs["targetSystem"] != "NLTT 8084" || inputs["maxJumps"] != int64(1) {
			return nil, errors.New("unexpected one-hop route request")
		}
		c.plotMapOpenMethod, _ = inputs["mapOpenMethod"].(string)
		if c.failPlot {
			return nil, errors.New("exact route plotting failed")
		}
		result := "PLOTTED"
		if c.dockedGuiFocus == 6 {
			result = "EXISTING"
		}
		return json.Marshal(map[string]any{
			"completed": true, "result": result, "routeId": interSystemInitialRouteID, "currentRouteId": interSystemInitialRouteID, "jumpCount": 1,
		})
	case "elite-dangerous/close-galaxy-map":
		if c.failClose {
			return nil, errors.New("could not verify closed Galaxy Map")
		}
		return json.RawMessage(`{"closed":true}`), nil
	case "elite-dangerous/filesystem/nav-route":
		return json.RawMessage(`{"state":"AVAILABLE"}`), nil
	case "elite-dangerous/nav-route-plan":
		if inputs["expectedDestinationSystem"] != "NLTT 8084" || inputs["maxJumps"] != int64(1) {
			return nil, errors.New("unexpected route verification")
		}
		routeID := interSystemInitialRouteID
		hopPosition := []int{1, 2, 3}
		if c.departed {
			routeID = interSystemDepartedRouteID
			if c.changedHop {
				hopPosition = []int{4, 5, 6}
			}
		}
		return json.Marshal(map[string]any{
			"routeId": routeID,
			"origin":  map[string]any{"name": "TEST ORIGIN", "systemAddress": 100, "starClass": "G", "starPos": []int{0, 1, 2}},
			"hops":    []any{map[string]any{"name": "NLTT 8084", "systemAddress": 123, "starClass": "K", "starPos": hopPosition, "index": 1}},
		})
	case "elite-dangerous/leave-station":
		if inputs["stationConfirmed"] != true {
			return nil, errors.New("departure was not authorized")
		}
		if c.departureError != nil {
			return nil, c.departureError
		}
		c.departed = true
		if c.queueRecoveryAddress != 0 {
			return json.Marshal(map[string]any{"completed": true, "queueRecovery": map[string]any{"systemAddress": c.queueRecoveryAddress}})
		}
		return json.RawMessage(`{"completed":true}`), nil
	case "elite-dangerous/restore-single-hop-route-target":
		c.mapOpenMethod, _ = inputs["mapOpenMethod"].(string)
		if c.failRouteTarget {
			return nil, errors.New("route target was not independently confirmed")
		}
		routeID := interSystemInitialRouteID
		if c.departed {
			routeID = interSystemDepartedRouteID
		}
		return json.Marshal(map[string]any{"targetLockConfirmed": true, "routeId": routeID, "targetSystemAddress": 123})
	case "elite-dangerous/hyperspace-jump-to-system":
		c.jumpStartModes = append(c.jumpStartModes, inputs["startMode"].(string))
		c.jumpTargetLocks = append(c.jumpTargetLocks, inputs["targetLockConfirmed"].(bool))
		if c.failJump {
			return nil, errors.New("FSD charging followed by stable hyperspace cockpit absence was not confirmed")
		}
		return json.RawMessage(`{"completed":true,"finalPhase":"ARRIVED_IN_SUPERCRUISE","arrivalEvidence":"JOURNAL_FSDJUMP","arrivalBrakeSent":true,"hyperspaceChargingConfirmed":true,"hyperspaceTransitConfirmed":true,"cockpitReturnConfirmations":2,"supercruiseHudConfirmations":2,"initialAlignment":{"coarseSamples":3,"fineSamples":3},"recoveryAlignment":null,"sampleCount":7}`), nil
	case "elite-dangerous/select-and-lock-destination":
		c.systemLocks++
		return json.RawMessage(`{"targetLocked":true,"result":"ACQUIRED"}`), nil
	case "elite-dangerous/align-station-target":
		profile, _ := inputs["controlProfile"].(string)
		c.alignProfiles = append(c.alignProfiles, profile)
		return json.RawMessage(`{"sampleCount":3}`), nil
	case "elite-dangerous/align-visible-target":
		return json.RawMessage(`{"sampleCount":3}`), nil
	case "elite-dangerous/hyperspace-state":
		if c.hyperspaceIndex >= len(c.hyperspaceStates) {
			return nil, errors.New("unexpected hyperspace-state observation")
		}
		state := c.hyperspaceStates[c.hyperspaceIndex]
		c.hyperspaceIndex++
		flight := "UNKNOWN"
		cockpit := "PRESENT"
		if state == "FSD_CHARGING" {
			flight = "FSD_CHARGING"
		}
		if state == "ALIGNMENT_REQUIRED" {
			flight = "FSD_ALIGNMENT_REQUIRED"
		}
		if state == "COCKPIT_ABSENT" {
			cockpit = "ABSENT"
		}
		return json.Marshal(map[string]any{"hyperspaceState": map[string]any{
			"state": state, "flightStatus": flight, "promptText": "", "cockpitHud": map[string]any{"state": cockpit},
		}})
	case "elite-dangerous/hyperspace-control":
		c.hyperspaceControls++
		return json.RawMessage(`{"control":"HyperSuperCombination"}`), nil
	case "elite-dangerous/set-throttle":
		percent, _ := inputs["percent"].(int64)
		c.throttles = append(c.throttles, percent)
		return json.Marshal(map[string]any{"control": map[int64]string{0: "SetSpeedZero", 100: "SetSpeed100"}[percent]})
	case "elite-dangerous/supercruise-hud-state":
		c.hudCalls++
		return json.RawMessage(`{"supercruiseHud":{"state":"ACTIVE"}}`), nil
	case "elite-dangerous/filesystem/journal-navigation-tail":
		c.journalCalls++
		if c.docked {
			if c.dockedJournalEvents != nil {
				return json.Marshal(map[string]any{"events": c.dockedJournalEvents})
			}
			origin := "TEST ORIGIN"
			if c.wrongOrigin {
				origin = "OTHER ORIGIN"
			}
			return json.Marshal(map[string]any{"events": []any{map[string]any{
				"event": "Location", "timestamp": "2026-08-12T00:00:00Z", "StarSystem": origin, "SystemAddress": 100,
			}}})
		}
		if c.resumeJournal {
			return json.RawMessage(`{"state":"AVAILABLE","events":[{"timestamp":"2026-08-12T07:56:44Z","event":"FSDJump","StarSystem":"Nltt 8084","SystemAddress":123,"JumpType":null,"RemainingJumpsInRoute":null}]}`), nil
		}
		if c.journalArrival && c.journalCalls > 1 {
			return json.RawMessage(`{"state":"AVAILABLE","events":[{"timestamp":"2026-08-10T11:03:03Z","event":"FSDJump","StarSystem":"Acihaut","SystemAddress":123,"JumpType":null,"RemainingJumpsInRoute":null}]}`), nil
		}
		return json.RawMessage(`{"state":"AVAILABLE","events":[{"timestamp":"2026-08-10T11:00:00Z","event":"FSDTarget","StarSystem":null,"SystemAddress":null,"JumpType":null,"RemainingJumpsInRoute":1}]}`), nil
	case "elite-dangerous/hyperspace-target-occlusion":
		state := "CLEAR"
		if c.occlusionIndex < len(c.occlusionStates) {
			state = c.occlusionStates[c.occlusionIndex]
			c.occlusionIndex++
		}
		ratio := 0.01
		if state != "CLEAR" {
			ratio = 0.8
		}
		return json.Marshal(map[string]any{"occlusion": map[string]any{"state": state, "brightRatio": ratio, "warmOrangeRatio": ratio, "stellarCoverageRatio": ratio, "centerCoverageRatio": ratio, "directionConfidence": 0.5, "recommendedControl": "PITCH_UP"}})
	case "elite-dangerous/clear-hyperspace-occlusion":
		c.occlusionEscapes++
		if inputs["startMode"] != "SUPERCRUISE" {
			return nil, errors.New("arrival clearance did not use existing Supercruise")
		}
		if c.failArrivalClearance {
			return nil, errors.New("sphere direction was not confirmed twice")
		}
		return json.RawMessage(`{"completed":true,"entryAlignmentEvidence":"EXISTING_SUPERCRUISE_FIXED_SPHERE_SEPARATION","fixedOutwardTurnCompleted":true,"fixedTurnDurationMs":6400,"supercruiseEscapeDurationMs":30000,"finalSupercruiseConfirmed":true,"finalCommandedThrottle":0}`), nil
	case "elite-dangerous/supercruise-target-position":
		c.targetCalls++
		return json.RawMessage(`{"target":{"state":"DETECTED","reason":"TARGET_LABEL_TO_MARKER_OFFSET_APPLIED"}}`), nil
	case "elite-dangerous/supercruise-assist-to-destination":
		if inputs["supercruiseConfirmed"] != true || inputs["normalSpaceConfirmed"] != false {
			return nil, errors.New("hyperspace arrival must resume existing Supercruise")
		}
		return json.RawMessage(`{"completed":true}`), nil
	case "elite-dangerous/dock-at-station":
		if inputs["targetName"] != "SURAYEV HUB" {
			return nil, errors.New("docking lost the frozen Station name")
		}
		c.dockingInputs = inputs
		return json.Marshal(map[string]any{"completed": true, "finalPhase": "VISUAL_CONFIRMATION_REQUIRED", "distanceSource": inputs["distanceSource"]})
	default:
		return nil, errors.New("unexpected inter-system child Action: " + id)
	}
}

func interSystemTransitPackageRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "inter-system-transit-to-station"))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func interSystemInputs() map[string]any {
	return map[string]any{
		"destinationSystem":             "NLTT 8084",
		"destinationStation":            "SURAYEV HUB",
		"startMode":                     "NORMAL_SPACE",
		"normalSpaceConfirmed":          true,
		"supercruiseConfirmed":          false,
		"stationCompatibilityConfirmed": true,
		"autoThrottleConfirmed":         true,
	}
}

func runEliteDockedTransit(t *testing.T, caller *interSystemTransitCaller, reporter *fixtureReporter) (json.RawMessage, error) {
	t.Helper()
	pkg, err := Load(interSystemTransitPackageRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	inputs := interSystemInputs()
	inputs["startMode"] = "DOCKED"
	inputs["normalSpaceConfirmed"] = false
	return (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, inputs, caller, reporter)
}

func TestEliteInterSystemTransitPlotsDockedThenRevalidatesBeforeJump(t *testing.T) {
	caller := &interSystemTransitCaller{docked: true, dockedJournalEvents: []any{
		map[string]any{"event": "Docked", "timestamp": "2026-08-12T00:00:00Z", "StarSystem": "TEST ORIGIN", "SystemAddress": 100},
		map[string]any{"event": "FSDTarget", "timestamp": "2026-08-12T00:00:01Z", "SystemAddress": 123},
	}}
	reporter := &fixtureReporter{}
	output, err := runEliteDockedTransit(t, caller, reporter)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"elite-dangerous/filesystem/status",
		"elite-dangerous/plot-route-to-system",
		"elite-dangerous/filesystem/nav-route",
		"elite-dangerous/nav-route-plan",
		"elite-dangerous/filesystem/journal-navigation-tail",
		"elite-dangerous/leave-station",
		"elite-dangerous/filesystem/nav-route",
		"elite-dangerous/nav-route-plan",
		"elite-dangerous/restore-single-hop-route-target",
		"elite-dangerous/hyperspace-jump-to-system",
	}
	if len(caller.calls) < len(want) || !equalStrings(caller.calls[:len(want)], want) {
		t.Fatalf("calls=%v", caller.calls)
	}
	if !equalStrings(caller.jumpStartModes, []string{"NORMAL_SPACE"}) ||
		!contains(string(output), interSystemInitialRouteID) ||
		!contains(joinEventPhases(reporter.payloads), "MATCHING_Docked:2026-08-12T00:00:00Z") ||
		!contains(joinEventPhases(reporter.payloads), "UNCHANGED_ONE_HOP:"+interSystemDepartedRouteID) {
		t.Fatalf("modes=%v output=%s events=%v", caller.jumpStartModes, output, reporter.payloads)
	}
}

func TestEliteInterSystemTransitDoesNotLaunchWithAnUnverifiedDockedRoute(t *testing.T) {
	for _, tc := range []struct {
		name   string
		caller *interSystemTransitCaller
		reason string
	}{
		{"undocked", &interSystemTransitCaller{}, "with Docked set"},
		{"plot failed", &interSystemTransitCaller{docked: true, failPlot: true}, "exact route plotting failed"},
		{"open map failed to close", &interSystemTransitCaller{docked: true, dockedGuiFocus: 6, failClose: true}, "could not verify closed Galaxy Map"},
		{"wrong origin", &interSystemTransitCaller{docked: true, wrongOrigin: true}, "does not match the latest Journal position"},
		{"no position", &interSystemTransitCaller{docked: true, dockedJournalEvents: []any{}}, "Journal tail contains no position"},
		{"later mismatch", &interSystemTransitCaller{docked: true, dockedJournalEvents: []any{
			map[string]any{"event": "Docked", "timestamp": "2026-08-12T00:00:00Z", "StarSystem": "TEST ORIGIN", "SystemAddress": 100},
			map[string]any{"event": "Location", "timestamp": "2026-08-12T00:00:01Z", "StarSystem": "OTHER ORIGIN", "SystemAddress": 123},
		}}, "does not match the latest Journal position"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runEliteDockedTransit(t, tc.caller, &fixtureReporter{})
			if err == nil || !contains(err.Error(), tc.reason) || tc.caller.departed || len(tc.caller.throttles) != 0 {
				t.Fatalf("error=%v calls=%v throttles=%v", err, tc.caller.calls, tc.caller.throttles)
			}
		})
	}
}

func TestEliteInterSystemTransitStopsAfterDepartureQueueExit(t *testing.T) {
	const reason = "AUTO_LAUNCH_QUEUE_REENTRY_UNVERIFIED: origin System was unavailable at the main menu"
	caller := &interSystemTransitCaller{docked: true, departureError: errors.New(reason)}
	_, err := runEliteDockedTransit(t, caller, &fixtureReporter{})
	if err == nil || !contains(err.Error(), reason) || len(caller.jumpStartModes) != 0 || len(caller.throttles) != 0 {
		t.Fatalf("error=%v calls=%v throttles=%v", err, caller.calls, caller.throttles)
	}
}

func TestEliteInterSystemTransitResumesFrozenRouteAfterSoloQueueRecovery(t *testing.T) {
	for _, systemAddress := range []int64{100, 999} {
		caller := &interSystemTransitCaller{docked: true, queueRecoveryAddress: systemAddress}
		_, err := runEliteDockedTransit(t, caller, &fixtureReporter{})
		if systemAddress == 100 {
			if err != nil || caller.mapOpenMethod != "BOUND_CONTROL" || !equalStrings(caller.jumpStartModes, []string{"NORMAL_SPACE"}) {
				t.Fatalf("error=%v map method=%s jumps=%v", err, caller.mapOpenMethod, caller.jumpStartModes)
			}
		} else if err == nil || !contains(err.Error(), "Solo departure recovery did not match") || len(caller.jumpStartModes) != 0 {
			t.Fatalf("error=%v jumps=%v", err, caller.jumpStartModes)
		}
	}
}

func TestEliteInterSystemTransitUsesExplicitMapMethodForPlotAndRestoration(t *testing.T) {
	pkg, err := Load(interSystemTransitPackageRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name             string
		startMode        string
		method           string
		docked           bool
		recoveredAddress int64
	}{
		{name: "bound control after reconnect", startMode: "NORMAL_SPACE", method: "BOUND_CONTROL"},
		{name: "explicit navigation after queue recovery", startMode: "DOCKED", method: "NAVIGATION", docked: true, recoveredAddress: 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inputs := interSystemInputs()
			inputs["startMode"] = tc.startMode
			inputs["normalSpaceConfirmed"] = !tc.docked
			inputs["mapOpenMethod"] = tc.method
			caller := &interSystemTransitCaller{docked: tc.docked, queueRecoveryAddress: tc.recoveredAddress}
			_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, inputs, caller, &fixtureReporter{})
			if err != nil || caller.plotMapOpenMethod != tc.method || caller.mapOpenMethod != tc.method {
				t.Fatalf("error=%v plot method=%s restoration method=%s", err, caller.plotMapOpenMethod, caller.mapOpenMethod)
			}
		})
	}
}

func TestEliteInterSystemTransitConfirmsStaleDockedFlagWithCurrentMenu(t *testing.T) {
	complete := []string{"STARPORT SERVICES", "AUTO LAUNCH", "DISEMBARK"}
	caller := &interSystemTransitCaller{docked: true, dockedStatusStale: true, dockedMenuFrames: []dockedTransitMenuFrame{
		{"capture-1", complete}, {"capture-2", []string{"STARPORT SERVICES", "DISEMBARK"}}, {"capture-3", complete},
	}}
	reporter := &fixtureReporter{}
	_, err := runEliteDockedTransit(t, caller, reporter)
	want := []string{
		"elite-dangerous/filesystem/status",
		"elite-dangerous/docked-cockpit-menu-text-regions",
		"elite-dangerous/docked-cockpit-menu-text-regions",
		"elite-dangerous/docked-cockpit-menu-text-regions",
		"elite-dangerous/plot-route-to-system",
	}
	if err != nil || len(caller.calls) < len(want) || !equalStrings(caller.calls[:len(want)], want) || !caller.departed {
		t.Fatalf("error=%v calls=%v", err, caller.calls)
	}
	if !contains(joinEventPhases(reporter.payloads), "STALE_DOCKED_FLAG_MENU_CONFIRMED:2026-08-12T00:00:02Z:2") {
		t.Fatalf("events=%s", joinEventPhases(reporter.payloads))
	}
}

func TestEliteInterSystemTransitDoesNotPlotAfterRepeatedDockedMenuCapture(t *testing.T) {
	repeated := dockedTransitMenuFrame{"same-capture", []string{"STARPORT SERVICES", "AUTO LAUNCH", "DISEMBARK"}}
	caller := &interSystemTransitCaller{docked: true, dockedStatusStale: true, dockedMenuFrames: []dockedTransitMenuFrame{
		repeated, repeated, repeated, repeated, repeated, repeated,
	}}
	_, err := runEliteDockedTransit(t, caller, &fixtureReporter{})
	if err == nil || !contains(err.Error(), "could not confirm a current docked cockpit menu") || caller.departed || len(caller.throttles) != 0 {
		t.Fatalf("error=%v calls=%v throttle=%v", err, caller.calls, caller.throttles)
	}
	for _, id := range caller.calls {
		if id == "elite-dangerous/plot-route-to-system" {
			t.Fatalf("same capture triggered route plotting: %v", caller.calls)
		}
	}
}

func TestEliteInterSystemTransitClosesMapOfAnExistingDockedRouteBeforeLaunch(t *testing.T) {
	caller := &interSystemTransitCaller{docked: true, dockedGuiFocus: 6}
	reporter := &fixtureReporter{}
	_, err := runEliteDockedTransit(t, caller, reporter)
	want := []string{
		"elite-dangerous/filesystem/status",
		"elite-dangerous/plot-route-to-system",
		"elite-dangerous/filesystem/nav-route",
		"elite-dangerous/nav-route-plan",
		"elite-dangerous/close-galaxy-map",
		"elite-dangerous/filesystem/nav-route",
		"elite-dangerous/nav-route-plan",
		"elite-dangerous/filesystem/journal-navigation-tail",
		"elite-dangerous/leave-station",
	}
	if err != nil || len(caller.calls) < len(want) || !equalStrings(caller.calls[:len(want)], want) ||
		!contains(joinEventPhases(reporter.payloads), "RESTORING_DOCKED_VIEW") {
		t.Fatalf("error=%v calls=%v", err, caller.calls)
	}
}

func TestEliteInterSystemTransitStopsWhenTheHopChangesDuringDeparture(t *testing.T) {
	caller := &interSystemTransitCaller{docked: true, changedHop: true}
	_, err := runEliteDockedTransit(t, caller, &fixtureReporter{})
	if err == nil || !contains(err.Error(), "route changed during departure") || !caller.departed ||
		len(caller.jumpStartModes) != 0 || !equalInt64s(caller.throttles, []int64{0}) {
		t.Fatalf("error=%v calls=%v throttles=%v", err, caller.calls, caller.throttles)
	}
}

func TestEliteInterSystemTransitAcceptsExplicitSupercruiseStart(t *testing.T) {
	pkg, err := Load(interSystemTransitPackageRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	caller := &interSystemTransitCaller{hyperspaceStates: []string{
		"COCKPIT_PRESENT", "FSD_CHARGING", "COCKPIT_ABSENT", "COCKPIT_ABSENT",
		"COCKPIT_PRESENT", "COCKPIT_PRESENT",
	}}
	inputs := interSystemInputs()
	inputs["startMode"] = "SUPERCRUISE"
	inputs["normalSpaceConfirmed"] = false
	inputs["supercruiseConfirmed"] = true
	_, err = (Runner{Sleep: func(context.Context, time.Duration) error { return nil }}).Run(
		context.Background(), pkg, inputs, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.jumpStartModes) != 1 || caller.jumpStartModes[0] != "SUPERCRUISE" {
		t.Fatalf("jumpStartModes=%v", caller.jumpStartModes)
	}
	if len(caller.jumpTargetLocks) != 1 || !caller.jumpTargetLocks[0] {
		t.Fatalf("jumpTargetLocks=%v", caller.jumpTargetLocks)
	}
}

func TestEliteInterSystemTransitBindsExplicitDockingSourceToResolvedSystem(t *testing.T) {
	pkg, err := Load(interSystemTransitPackageRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, start := range []string{"NORMAL_SPACE", "ARRIVED_SUPERCRUISE"} {
		t.Run(start, func(t *testing.T) {
			caller := &interSystemTransitCaller{resumeJournal: start == "ARRIVED_SUPERCRUISE"}
			inputs := interSystemInputs()
			inputs["startMode"] = start
			inputs["normalSpaceConfirmed"] = !caller.resumeJournal
			inputs["supercruiseConfirmed"] = caller.resumeJournal
			inputs["dockingDistanceSource"] = "TARGET_LOCK_HUD_OCR"
			_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, inputs, caller, &fixtureReporter{})
			if err != nil || caller.dockingInputs["targetSystemAddress"] != int64(123) || caller.dockingInputs["distanceSource"] != "TARGET_LOCK_HUD_OCR" {
				t.Fatalf("docking inputs=%v error=%v", caller.dockingInputs, err)
			}
		})
	}
}

func TestEliteInterSystemTransitComposesVisualSingleHopAndDocking(t *testing.T) {
	pkg, err := Load(interSystemTransitPackageRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	caller := &interSystemTransitCaller{hyperspaceStates: []string{
		"COCKPIT_PRESENT",
		"FSD_CHARGING", "COCKPIT_PRESENT", "COCKPIT_ABSENT", "COCKPIT_ABSENT",
		"COCKPIT_ABSENT", "COCKPIT_PRESENT", "COCKPIT_ABSENT", "COCKPIT_PRESENT", "COCKPIT_PRESENT",
	}}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: func(context.Context, time.Duration) error { return nil }}).Run(
		context.Background(), pkg, interSystemInputs(), caller, reporter,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(string(output), `"finalPhase":"VISUAL_CONFIRMATION_REQUIRED"`) ||
		!contains(string(output), `"arrivalStarClearanceCompleted":true`) ||
		!contains(string(output), `"arrivalStarClearanceEvidence":"EXISTING_SUPERCRUISE_FIXED_SPHERE_SEPARATION"`) ||
		!contains(string(output), `"routeId":"2026-08-12T00:00:00Z:123:1"`) ||
		!contains(string(output), `"destinationSystem":"NLTT 8084"`) ||
		!contains(string(output), `"destinationStation":"SURAYEV HUB"`) ||
		caller.systemLocks != 1 || caller.hudCalls != 0 || caller.targetCalls != 0 {
		t.Fatalf("output=%s locks=%d hud=%d target=%d", output, caller.systemLocks, caller.hudCalls, caller.targetCalls)
	}
	if len(caller.throttles) != 0 {
		t.Fatalf("throttles=%v", caller.throttles)
	}
	joined := joinEventPhases(reporter.payloads)
	for _, phase := range []string{"PLOTTING_ROUTE", "ROUTE_READY", "SYSTEM_LOCKED", "FSD_CHARGING", "HYPERSPACE_TRANSIT", "DESTINATION_SYSTEM_CONFIRMED", "ARRIVAL_STAR_CLEARANCE", "ARRIVAL_STAR_CLEARANCE_COMPLETED", "STATION_LOCKED", "SUPERCRUISE_TO_STATION", "DOCKING", "VISUAL_CONFIRMATION_REQUIRED"} {
		if !contains(joined, phase) {
			t.Fatalf("missing phase %s in %s", phase, joined)
		}
	}
	jumpIndex, clearanceIndex, stationIndex := -1, -1, -1
	for index, call := range caller.calls {
		if call == "elite-dangerous/hyperspace-jump-to-system" && jumpIndex < 0 {
			jumpIndex = index
		}
		if call == "elite-dangerous/clear-hyperspace-occlusion" && clearanceIndex < 0 {
			clearanceIndex = index
		}
		if call == "elite-dangerous/select-and-lock-destination" && stationIndex < 0 {
			stationIndex = index
		}
	}
	if !(jumpIndex >= 0 && clearanceIndex > jumpIndex && stationIndex > clearanceIndex) {
		t.Fatalf("unsafe call order: %v", caller.calls)
	}
}

func TestEliteInterSystemTransitFailsBeforeStationLockWhenArrivalClearanceFails(t *testing.T) {
	pkg, err := Load(interSystemTransitPackageRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	caller := &interSystemTransitCaller{failArrivalClearance: true}
	_, err = (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, interSystemInputs(), caller, &fixtureReporter{})
	if err == nil || !contains(err.Error(), "sphere direction was not confirmed twice") {
		t.Fatalf("err=%v", err)
	}
	if caller.systemLocks != 0 {
		t.Fatalf("station lock ran after failed arrival clearance: calls=%v", caller.calls)
	}
	for _, percent := range caller.throttles {
		if percent != 0 {
			t.Fatalf("unexpected throttle after failed arrival clearance: %v", caller.throttles)
		}
	}
}

func TestEliteInterSystemTransitResumesAfterExactDestinationFSDJump(t *testing.T) {
	pkg, err := Load(interSystemTransitPackageRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	caller := &interSystemTransitCaller{resumeJournal: true}
	inputs := interSystemInputs()
	inputs["startMode"] = "ARRIVED_SUPERCRUISE"
	inputs["normalSpaceConfirmed"] = false
	inputs["supercruiseConfirmed"] = true
	output, err := (Runner{Sleep: func(context.Context, time.Duration) error { return nil }}).Run(
		context.Background(), pkg, inputs, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(string(output), `"destinationSystemArrivalEvidence":"JOURNAL_FSDJUMP_RESUME"`) ||
		!contains(string(output), `"routeId":"RESUME:2026-08-12T07:56:44Z"`) {
		t.Fatalf("output=%s", output)
	}
	for _, id := range caller.calls {
		if id == "elite-dangerous/plot-route-to-system" || id == "elite-dangerous/hyperspace-jump-to-system" {
			t.Fatalf("resume repeated completed inter-System phase: %s", id)
		}
	}
	if caller.systemLocks != 1 || caller.hudCalls != 2 {
		t.Fatalf("station locks=%d hudCalls=%d", caller.systemLocks, caller.hudCalls)
	}
}

func TestEliteInterSystemTransitResumeAcceptsCanonicalJournalCaseForUppercaseInput(t *testing.T) {
	pkg, err := Load(interSystemTransitPackageRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	caller := &interSystemTransitCaller{resumeJournal: true}
	inputs := interSystemInputs()
	inputs["destinationSystem"] = "NLTT 8084"
	inputs["startMode"] = "ARRIVED_SUPERCRUISE"
	inputs["normalSpaceConfirmed"] = false
	inputs["supercruiseConfirmed"] = true
	output, err := (Runner{Sleep: func(context.Context, time.Duration) error { return nil }}).Run(
		context.Background(), pkg, inputs, caller, &fixtureReporter{},
	)
	if err != nil || !contains(string(output), `"destinationSystemArrivalEvidence":"JOURNAL_FSDJUMP_RESUME"`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
}

func TestEliteInterSystemTransitLeavesFlightCompensationToJumpChild(t *testing.T) {
	pkg, err := Load(interSystemTransitPackageRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	caller := &interSystemTransitCaller{failJump: true}
	_, err = (Runner{Sleep: func(context.Context, time.Duration) error { return nil }}).Run(
		context.Background(), pkg, interSystemInputs(), caller, &fixtureReporter{},
	)
	if err == nil || !contains(err.Error(), "FSD charging followed by stable hyperspace cockpit absence was not confirmed") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.throttles) != 0 {
		t.Fatalf("transit parent overrode its jump child: %v", caller.throttles)
	}
	for _, id := range caller.calls {
		if id == "elite-dangerous/supercruise-control" || id == "elite-dangerous/filesystem/status" {
			t.Fatalf("forbidden fallback Action called: %s", id)
		}
	}
}

func TestEliteInterSystemTransitDoesNotJumpFromAnUnconfirmedRouteTarget(t *testing.T) {
	pkg, err := Load(interSystemTransitPackageRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	caller := &interSystemTransitCaller{failRouteTarget: true}
	_, err = (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, interSystemInputs(), caller, &fixtureReporter{})
	if err == nil || !contains(err.Error(), "route target was not independently confirmed") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.jumpStartModes) != 0 || !equalInt64s(caller.throttles, []int64{0}) {
		t.Fatalf("unconfirmed target reached jump: modes=%v throttles=%v", caller.jumpStartModes, caller.throttles)
	}
}

func equalInt64s(left, right []int64) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func joinEventPhases(payloads []json.RawMessage) string {
	joined := ""
	for _, payload := range payloads {
		if len(joined) != 0 {
			joined += ","
		}
		joined += string(payload)
	}
	return joined
}

type hyperspaceStateCaller struct {
	flightState  string
	cockpitState string
}

func (c *hyperspaceStateCaller) Call(_ context.Context, id string, _ map[string]any) (json.RawMessage, error) {
	switch id {
	case "elite-dangerous/flight-prompt-text":
		return json.RawMessage(`{"text":"PRESS TO ABORT"}`), nil
	case "elite-dangerous/flight-status":
		return json.Marshal(map[string]any{"flightStatus": map[string]any{"state": c.flightState}, "source": map[string]any{"text": "PRESS TO ABORT"}})
	case "elite-dangerous/cockpit-hud-presence":
		return json.Marshal(map[string]any{"cockpitHud": map[string]any{"state": c.cockpitState, "orangePixelCount": 0, "chargeCyanPixelCount": 0, "hudPixelCount": 0, "minimumHudPixels": 150}, "profile": map[string]any{"capturedAt": "2026-08-10T00:00:00Z"}})
	default:
		return nil, errors.New("unexpected hyperspace-state child Action: " + id)
	}
}

func TestEliteHyperspaceStatePreservesSingleFrameEvidence(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "hyperspace-state"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		flight, cockpit, want string
	}{
		{flight: "FSD_CHARGING", cockpit: "PRESENT", want: "FSD_CHARGING"},
		{flight: "FSD_ALIGNMENT_REQUIRED", cockpit: "PRESENT", want: "ALIGNMENT_REQUIRED"},
		{flight: "UNKNOWN", cockpit: "ABSENT", want: "COCKPIT_ABSENT"},
		{flight: "UNKNOWN", cockpit: "PRESENT", want: "COCKPIT_PRESENT"},
	} {
		output, err := (Runner{Sleep: func(context.Context, time.Duration) error { return nil }}).Run(
			context.Background(), pkg, map[string]any{}, &hyperspaceStateCaller{flightState: test.flight, cockpitState: test.cockpit}, &fixtureReporter{},
		)
		if err != nil || !contains(string(output), `"state":"`+test.want+`"`) {
			t.Fatalf("flight=%s cockpit=%s output=%s error=%v", test.flight, test.cockpit, output, err)
		}
	}
}
