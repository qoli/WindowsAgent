package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type alignVisibleTargetCaller struct {
	heats           []json.RawMessage
	positions       []json.RawMessage
	flightStatuses  []json.RawMessage
	posErrors       []error
	controls        []string
	holds           []int64
	positionActions []string
	positionInputs  []map[string]any
	heatIndex       int
	posIndex        int
	flightIndex     int
}

func (c *alignVisibleTargetCaller) Call(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	switch id {
	case "elite-dangerous/ship-heat":
		if c.heatIndex >= len(c.heats) {
			return nil, errors.New("unexpected heat observation")
		}
		value := c.heats[c.heatIndex]
		c.heatIndex++
		return value, nil
	case "elite-dangerous/flight-status":
		if c.flightIndex >= len(c.flightStatuses) {
			return nil, errors.New("unexpected flight-status observation")
		}
		value := c.flightStatuses[c.flightIndex]
		c.flightIndex++
		return value, nil
	case "elite-dangerous/escape-vector-visible-position", "elite-dangerous/supercruise-target-position", "elite-dangerous/supercruise-visible-reticle-position", "elite-dangerous/track-visible-target-reticle":
		c.positionActions = append(c.positionActions, id)
		c.positionInputs = append(c.positionInputs, inputs)
		if len(c.posErrors) > 0 {
			err := c.posErrors[0]
			c.posErrors = c.posErrors[1:]
			return nil, err
		}
		if c.posIndex >= len(c.positions) {
			return nil, errors.New("unexpected position observation")
		}
		value := c.positions[c.posIndex]
		c.posIndex++
		return value, nil
	case "elite-dangerous/ship-attitude-control":
		control := inputs["control"].(string)
		c.controls = append(c.controls, control)
		c.holds = append(c.holds, inputs["holdMs"].(int64))
		return json.Marshal(map[string]any{"control": control})
	default:
		return nil, errors.New("unexpected align-visible-target child Action: " + id)
	}
}

func TestEliteAlignVisibleTargetAcquiresIdentityThenTracksReticle(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 23)},
		positions: []json.RawMessage{
			visiblePosition(8, 6, 10),
			visiblePosition(7, 5, 8.6),
			visiblePosition(6, 4, 7.3),
			visiblePosition(5, 3, 5.8),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "LP 298-42", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	want := []string{
		"elite-dangerous/supercruise-target-position",
		"elite-dangerous/supercruise-visible-reticle-position",
		"elite-dangerous/supercruise-visible-reticle-position",
		"elite-dangerous/supercruise-visible-reticle-position",
	}
	if len(caller.positionActions) != len(want) {
		t.Fatalf("position Actions=%v want=%v", caller.positionActions, want)
	}
	for index := range want {
		if caller.positionActions[index] != want[index] {
			t.Fatalf("position Actions=%v want=%v", caller.positionActions, want)
		}
		if caller.positionActions[index] == "elite-dangerous/supercruise-target-position" && caller.positionInputs[index]["reticleEvidencePolicy"] != "HUD_OVERLAY_AWARE" {
			t.Fatalf("identity inputs=%v", caller.positionInputs[index])
		}
		if caller.positionActions[index] == "elite-dangerous/supercruise-visible-reticle-position" && caller.positionInputs[index]["evidencePolicy"] != "HUD_OVERLAY_AWARE" {
			t.Fatalf("tracking inputs=%v", caller.positionInputs[index])
		}
	}
	events := joinEventPhases(reporter.payloads)
	if !contains(events, `"observationMode":"IDENTITY_ACQUISITION"`) ||
		strings.Count(events, `"observationMode":"RETICLE_TRACKING"`) != 4 {
		t.Fatalf("events=%s", events)
	}
}

func TestEliteAlignVisibleTargetCompletesFromConcurrentBlueZoneGateDuringUnknownHeat(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		flightStatuses: []json.RawMessage{
			visibleFlightStatus("UNKNOWN", "MOVE THROTTLE TO BLUE ZONE"),
			visibleFlightStatus("UNKNOWN", "MOVE THROTTLE TO BLUE ZONE"),
		},
	}
	for index := 0; index < 8; index++ {
		caller.heats = append(caller.heats, visibleHeat("UNKNOWN", nil))
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "DROWNED RAT ORBITAL", "stopBeforeAlign": false, "centerHintConfirmed": true, "confirmedHintProfile": "SUPERCRUISE_ASSIST", "blueZoneGateEnabled": true, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completionEvidence":"BLUE_ZONE_GAME_ALIGNMENT_CONFIRMED"`) || !contains(string(output), `"blueZoneConfirmations":2`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if caller.heatIndex != 8 || caller.flightIndex != 2 || len(caller.positionActions) != 0 || len(caller.controls) != 0 {
		t.Fatalf("heat=%d flight=%d positions=%v controls=%v", caller.heatIndex, caller.flightIndex, caller.positionActions, caller.controls)
	}
	events := joinEventPhases(reporter.payloads)
	if !contains(events, `BLUE_ZONE_ALIGNMENT_GATE_1_OF_2`) || !contains(events, `BLUE_ZONE_ALIGNMENT_GATE_2_OF_2`) || !contains(events, `"phase":"COMPLETED"`) {
		t.Fatalf("events=%s", events)
	}
}

func TestEliteAlignVisibleTargetDoesNotCompleteFromInterruptedBlueZoneGate(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		flightStatuses: []json.RawMessage{
			visibleFlightStatus("UNKNOWN", "MOVE THROTTLE TO BLUE ZONE"),
			visibleFlightStatus("UNKNOWN", ""),
		},
	}
	for index := 0; index < 8; index++ {
		caller.heats = append(caller.heats, visibleHeat("UNKNOWN", nil))
	}
	_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "DROWNED RAT ORBITAL", "stopBeforeAlign": false, "centerHintConfirmed": true, "confirmedHintProfile": "SUPERCRUISE_ASSIST", "blueZoneGateEnabled": true, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, &fixtureReporter{})
	if err == nil || !contains(err.Error(), "safe strict heat checkpoint") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.positionActions) != 0 || len(caller.controls) != 0 {
		t.Fatalf("interrupted Gate authorized alignment: positions=%v controls=%v", caller.positionActions, caller.controls)
	}
}

func TestEliteAlignVisibleTargetPollsBlueZoneWhileCVKeepsAligning(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 23)},
		flightStatuses: []json.RawMessage{
			visibleFlightStatus("UNKNOWN", "MOVE THROTTLE TO BLUE ZONE"),
			visibleFlightStatus("UNKNOWN", "MOVE THROTTLE TO BLUE ZONE"),
		},
		positions: []json.RawMessage{
			visiblePositionWithPresentation(35, -40, 53.2, "DASHED"),
			visiblePositionWithPresentation(29, -34, 44.7, "DASHED"),
		},
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "DROWNED RAT ORBITAL", "stopBeforeAlign": false, "centerHintConfirmed": true, "confirmedHintProfile": "SUPERCRUISE_ASSIST", "blueZoneGateEnabled": true, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, &fixtureReporter{})
	if err != nil || !contains(string(output), `"completionEvidence":"BLUE_ZONE_GAME_ALIGNMENT_CONFIRMED"`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if len(caller.controls) != 1 || caller.flightIndex != 2 || caller.posIndex != 2 {
		t.Fatalf("controls=%v flight=%d positions=%d", caller.controls, caller.flightIndex, caller.posIndex)
	}
}

func TestEliteAlignVisibleTargetAcceptsIdentityBoundDashedReticle(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 23)},
		positions: []json.RawMessage{
			visiblePositionWithPresentation(9, 6, 10.8, "DASHED"),
			visiblePositionWithPresentation(8, 5, 9.4, "DASHED"),
			visiblePositionWithPresentation(7, 4, 8.1, "DASHED"),
			visiblePositionWithPresentation(6, 3, 6.7, "DASHED"),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "ARIETIS SECTOR LO-F A12-1", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) || !contains(string(output), `"presentation":"DASHED"`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if len(caller.controls) != 0 {
		t.Fatalf("already-centred dashed reticle authorized controls: %v", caller.controls)
	}
	if strings.Count(joinEventPhases(reporter.payloads), `"presentation":"DASHED"`) != 5 {
		t.Fatalf("events=%s", joinEventPhases(reporter.payloads))
	}
}

func TestEliteAlignVisibleTargetStartsConfirmedAssistAtProfileHint(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 23)},
		positions: []json.RawMessage{
			visiblePositionWithPresentation(9, -6, 10.8, "DASHED"),
			visiblePositionWithPresentation(8, -5, 9.4, "DASHED"),
			visiblePositionWithPresentation(7, -4, 8.1, "DASHED"),
			visiblePositionWithPresentation(6, -3, 6.7, "DASHED"),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "DROWNED RAT ORBITAL", "stopBeforeAlign": false, "centerHintConfirmed": true, "confirmedHintProfile": "SUPERCRUISE_ASSIST", "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) || !contains(string(output), `"presentation":"DASHED"`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if len(caller.positionActions) != 4 {
		t.Fatalf("position Actions=%v", caller.positionActions)
	}
	for index, actionID := range caller.positionActions {
		if actionID != "elite-dangerous/supercruise-visible-reticle-position" {
			t.Fatalf("confirmed centre called %s at %d; actions=%v", actionID, index, caller.positionActions)
		}
	}
	if caller.positionInputs[0]["hintX"].(int64) != 930 || caller.positionInputs[0]["hintY"].(int64) != 450 ||
		caller.positionInputs[1]["hintX"].(int64) != 939 || caller.positionInputs[1]["hintY"].(int64) != 522 {
		t.Fatalf("profile candidate and validation inputs=%v", caller.positionInputs[:2])
	}
	events := joinEventPhases(reporter.payloads)
	if !contains(events, `PROFILE_HINT_RELOCALIZATION_TRIGGERED`) ||
		!contains(events, `"relocalizationState":"CANDIDATE_FOUND"`) ||
		!contains(events, `"relocalizationState":"VALIDATED"`) ||
		contains(events, `"observationMode":"IDENTITY_ACQUISITION"`) {
		t.Fatalf("events=%s", events)
	}
}

func TestEliteAlignVisibleTargetRequiresCallerOwnedConfirmedHintProfile(t *testing.T) {
	for _, test := range []struct {
		name   string
		inputs map[string]any
		want   string
	}{
		{
			name: "confirmed centre cannot use NONE",
			inputs: map[string]any{
				"targetName": "DROWNED RAT ORBITAL", "stopBeforeAlign": false, "centerHintConfirmed": true, "confirmedHintProfile": "NONE", "positionSource": "DESTINATION", "heatPolicy": "STRICT",
			},
			want: "centerHintConfirmed requires HYPERSPACE_CHARGE or SUPERCRUISE_ASSIST confirmedHintProfile",
		},
		{
			name: "profile requires confirmed centre",
			inputs: map[string]any{
				"targetName": "DROWNED RAT ORBITAL", "stopBeforeAlign": false, "centerHintConfirmed": false, "confirmedHintProfile": "SUPERCRUISE_ASSIST", "positionSource": "DESTINATION", "heatPolicy": "STRICT",
			},
			want: "confirmedHintProfile requires centerHintConfirmed",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), test.inputs, &alignVisibleTargetCaller{}, &fixtureReporter{})
			if err == nil || !contains(err.Error(), test.want) {
				t.Fatalf("error=%v", err)
			}
		})
	}
}

func TestEliteAlignVisibleTargetRelocalizesInitialConfirmedCenterThroughReviewedAlternateHint(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 23)},
		positions: []json.RawMessage{
			visiblePositionWithPresentation(-153, -195, 247.9, "DASHED"),
			visiblePositionWithPresentation(-153, -195, 247.9, "DASHED"),
			visiblePositionWithPresentation(9, -6, 10.8, "DASHED"),
			visiblePositionWithPresentation(8, -5, 9.4, "DASHED"),
			visiblePositionWithPresentation(7, -4, 8.1, "DASHED"),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "ARIETIS SECTOR LO-F A12-1", "stopBeforeAlign": false, "centerHintConfirmed": true, "confirmedHintProfile": "HYPERSPACE_CHARGE", "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	for index, actionID := range caller.positionActions {
		if actionID != "elite-dangerous/supercruise-visible-reticle-position" {
			t.Fatalf("confirmed hint used a different classifier %s at %d; actions=%v", actionID, index, caller.positionActions)
		}
	}
	if caller.positionInputs[0]["hintX"].(int64) != 800 || caller.positionInputs[0]["hintY"].(int64) != 345 ||
		caller.positionInputs[1]["hintX"].(int64) != 807 || caller.positionInputs[1]["hintY"].(int64) != 345 {
		t.Fatalf("position inputs=%v", caller.positionInputs[:2])
	}
	events := joinEventPhases(reporter.payloads)
	if !contains(events, `PROFILE_HINT_RELOCALIZATION_TRIGGERED`) ||
		!contains(events, `"observationMode":"RETICLE_RELOCALIZATION"`) ||
		!contains(events, `"confirmedHintProfile":"HYPERSPACE_CHARGE"`) ||
		!contains(events, `"relocalizationHintX":800`) || !contains(events, `"relocalizationHintY":345`) ||
		!contains(events, `"relocalizationState":"CANDIDATE_FOUND"`) ||
		!contains(events, `"relocalizationState":"VALIDATED"`) ||
		contains(events, `"observationMode":"IDENTITY_ACQUISITION"`) {
		t.Fatalf("events=%s", events)
	}
}

func TestEliteAlignVisibleTargetBiasesAssistTrackingROIWithoutBiasingControlTarget(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 23)},
		positions: []json.RawMessage{
			visiblePositionWithPresentation(3, -91, 91.0, "DASHED"), // true centre 963,449
			visiblePositionWithPresentation(3, -91, 91.0, "DASHED"), // fresh local validation
			visiblePositionWithPresentation(9, -6, 10.8, "DASHED"),
			visiblePositionWithPresentation(8, -5, 9.4, "DASHED"),
			visiblePositionWithPresentation(7, -4, 8.1, "DASHED"),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "DROWNED RAT ORBITAL", "stopBeforeAlign": false, "centerHintConfirmed": true, "confirmedHintProfile": "SUPERCRUISE_ASSIST", "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if caller.positionInputs[0]["hintX"].(int64) != 930 || caller.positionInputs[0]["hintY"].(int64) != 450 ||
		caller.positionInputs[1]["hintX"].(int64) != 933 || caller.positionInputs[1]["hintY"].(int64) != 437 {
		t.Fatalf("position inputs=%v", caller.positionInputs[:2])
	}
	if len(caller.controls) == 0 || caller.controls[0] != "PITCH_UP" {
		t.Fatalf("control must use true offset (3,-91), controls=%v", caller.controls)
	}
	events := joinEventPhases(reporter.payloads)
	if !contains(events, `"trackingHintX":933`) || !contains(events, `"trackingHintY":437`) ||
		!contains(events, `"offsetX":3`) || !contains(events, `"offsetY":-91`) ||
		!contains(events, `"command":"PITCH_UP"`) {
		t.Fatalf("events=%s", events)
	}
}

func TestEliteAlignVisibleTargetFailsWhenReviewedAlternateHintIsUnknown(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats:     []json.RawMessage{visibleHeat("KNOWN", 23)},
		positions: []json.RawMessage{unknownVisiblePosition()},
	}
	reporter := &fixtureReporter{}
	_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "DROWNED RAT ORBITAL", "stopBeforeAlign": false, "centerHintConfirmed": true, "confirmedHintProfile": "SUPERCRUISE_ASSIST", "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err == nil || !contains(err.Error(), "profile reticle hint did not produce an unambiguous current-frame position") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.controls) != 0 || len(caller.positionActions) != 1 {
		t.Fatalf("positions=%v controls=%v", caller.positionActions, caller.controls)
	}
	events := joinEventPhases(reporter.payloads)
	if caller.positionInputs[0]["hintX"].(int64) != 930 || caller.positionInputs[0]["hintY"].(int64) != 450 ||
		!contains(events, `"relocalizationState":"MISS"`) || !contains(events, `"relocalizationAttempt":1`) ||
		!contains(events, `"confirmedHintProfile":"SUPERCRUISE_ASSIST"`) ||
		!contains(events, `"relocalizationHintX":930`) || !contains(events, `"relocalizationHintY":450`) {
		t.Fatalf("events=%s", events)
	}
}

func TestEliteAlignVisibleTargetPreservesRejectedPlaneEvidenceOnProfileHintFailure(t *testing.T) {
	position := map[string]any{}
	if err := json.Unmarshal(unknownVisiblePosition(), &position); err != nil {
		t.Fatal(err)
	}
	position["target"].(map[string]any)["reason"] = "NO_EVIDENCE_PLANE_CONFIRMED_RETICLE"
	planes := []any{}
	for index, name := range []string{"STRICT_RGB", "ORANGE_OPPONENT", "HSV_ORANGE"} {
		planes = append(planes, map[string]any{
			"name": name, "state": "REJECTED", "reason": []string{"EMPTY_PLANE", "CENTER_COVARIANCE_HIGH", "MULTIMODAL_CENTER_AMBIGUOUS"}[index],
			"pixelCount": 100 * index, "structuralCoverage": 0.5, "circleFitPointCount": 40, "circleFitInlierCount": 36,
			"circleFitResidualP95": 1.5, "centerCovarianceTrace": 4.5, "centerModeCount": index,
			"pixels": "must not enter the durable stream",
		})
	}
	position["evidence"] = map[string]any{
		"capturedAt": "2026-01-01T00:00:00Z", "region": map[string]any{"x": 730, "y": 275, "w": 140, "h": 140},
		"requestedPolicy": "HUD_OVERLAY_AWARE", "selectionReason": "NO_EVIDENCE_PLANE_CONFIRMED_RETICLE", "planes": planes,
	}
	raw, err := json.Marshal(position)
	if err != nil {
		t.Fatal(err)
	}
	caller := &alignVisibleTargetCaller{heats: []json.RawMessage{visibleHeat("KNOWN", 23)}, positions: []json.RawMessage{raw}}
	reporter := &fixtureReporter{}
	_, err = (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "TEST SYSTEM", "stopBeforeAlign": false, "centerHintConfirmed": true, "confirmedHintProfile": "HYPERSPACE_CHARGE",
	}, caller, reporter)
	if err == nil || !contains(err.Error(), "NO_EVIDENCE_PLANE_CONFIRMED_RETICLE") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.controls) != 0 || len(caller.positionActions) != 1 {
		t.Fatalf("rejected evidence authorized extra work: positions=%v controls=%v", caller.positionActions, caller.controls)
	}
	events := joinEventPhases(reporter.payloads)
	for _, want := range []string{
		`"targetReason":"NO_EVIDENCE_PLANE_CONFIRMED_RETICLE"`, `"reticleDiagnostics":{"planes":[`,
		`"reason":"EMPTY_PLANE"`, `"reason":"CENTER_COVARIANCE_HIGH"`, `"reason":"MULTIMODAL_CENTER_AMBIGUOUS"`,
		`"region":{"h":140,"w":140,"x":730,"y":275}`, `"requestedPolicy":"HUD_OVERLAY_AWARE"`,
		`"circleFitInlierCount":36`, `"centerCovarianceTrace":4.5`, `"reticleCapturedAt":"2026-01-01T00:00:00Z"`,
		`"trackingHintX":800`, `"trackingHintY":345`, `"relocalizationState":"MISS"`,
	} {
		if !contains(events, want) {
			t.Fatalf("missing %s in events=%s", want, events)
		}
	}
	if contains(events, "must not enter") || contains(events, `"pixels"`) {
		t.Fatalf("raw image content entered stream: %s", events)
	}
}

func TestEliteAlignVisibleTargetFailsWhenFreshLocalTrackContradictsRelocationCandidate(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 23)},
		positions: []json.RawMessage{
			visiblePositionWithPresentation(2, -92, 92.0, "DASHED"),
			visiblePositionWithPresentation(20, -70, 72.8, "DASHED"),
		},
	}
	reporter := &fixtureReporter{}
	_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "DROWNED RAT ORBITAL", "stopBeforeAlign": false, "centerHintConfirmed": true, "confirmedHintProfile": "SUPERCRUISE_ASSIST", "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err == nil || !contains(err.Error(), "relocalized reticle candidate contradicted the next current-frame local track") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.controls) != 0 {
		t.Fatalf("contradicted candidate authorized controls=%v", caller.controls)
	}
	if caller.positionInputs[0]["hintX"].(int64) != 930 || caller.positionInputs[0]["hintY"].(int64) != 450 ||
		caller.positionInputs[1]["hintX"].(int64) != 932 || caller.positionInputs[1]["hintY"].(int64) != 436 {
		t.Fatalf("position inputs=%v", caller.positionInputs)
	}
	events := joinEventPhases(reporter.payloads)
	if !contains(events, `"relocalizationState":"CONTRADICTED"`) || !contains(events, `RELOCALIZED_CANDIDATE_LOCAL_VALIDATION_CONTRADICTED`) {
		t.Fatalf("events=%s", events)
	}
}

func TestEliteAlignVisibleTargetFailsWhenFreshLocalValidationIsUnknown(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 23)},
		positions: []json.RawMessage{
			visiblePositionWithPresentation(2, -92, 92.0, "DASHED"),
			unknownVisiblePosition(),
		},
	}
	reporter := &fixtureReporter{}
	_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "DROWNED RAT ORBITAL", "stopBeforeAlign": false, "centerHintConfirmed": true, "confirmedHintProfile": "SUPERCRUISE_ASSIST", "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err == nil || !contains(err.Error(), "relocalized reticle candidate was not confirmed by the next current-frame local track") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.controls) != 0 {
		t.Fatalf("UNKNOWN local validation authorized controls=%v", caller.controls)
	}
	if caller.positionInputs[0]["hintX"].(int64) != 930 || caller.positionInputs[0]["hintY"].(int64) != 450 ||
		caller.positionInputs[1]["hintX"].(int64) != 932 || caller.positionInputs[1]["hintY"].(int64) != 436 {
		t.Fatalf("position inputs=%v", caller.positionInputs)
	}
	events := joinEventPhases(reporter.payloads)
	if !contains(events, `"relocalizationState":"MISS"`) || !contains(events, `RELOCALIZED_CANDIDATE_LOCAL_VALIDATION_UNKNOWN`) {
		t.Fatalf("events=%s", events)
	}
}

func TestEliteAlignVisibleTargetKeepsContinuousReticleTrackThroughPillarOcclusion(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 46), visibleHeat("KNOWN", 46)},
		positions: []json.RawMessage{
			visiblePosition(320, -120, 341.8),
			visiblePosition(280, -100, 297.3),
			visiblePosition(240, -80, 253.0),
			visiblePosition(200, -60, 208.8),
			visiblePosition(160, -40, 164.9),
			visiblePosition(120, -20, 121.7),
			visiblePosition(80, -10, 80.6),
			visiblePosition(40, -8, 40.8),
			visiblePosition(18, -4, 18.4),
			visiblePosition(8, -4, 8.9),
			visiblePosition(7, -3, 7.6),
			visiblePosition(6, -2, 6.3),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "Aasgananu", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	identityCalls := 0
	for _, actionID := range caller.positionActions {
		if actionID == "elite-dangerous/supercruise-target-position" {
			identityCalls++
		}
	}
	if identityCalls != 1 {
		t.Fatalf("continuous reticle track unnecessarily reacquired occluded identity: actions=%v", caller.positionActions)
	}
}

func TestEliteAlignVisibleTargetAllowsMoreThanEightyConvergingMicroPulses(t *testing.T) {
	caller := &alignVisibleTargetCaller{}
	for index := 0; index < 100; index++ {
		caller.heats = append(caller.heats, visibleHeat("KNOWN", 24))
	}
	caller.positions = append(caller.positions, visiblePosition(80, -400, 407.9))
	for index := 0; index < 140; index++ {
		caller.positions = append(caller.positions, visiblePosition(80, -400+float64(index), 400))
	}
	for index := 0; index < 10; index++ {
		caller.positions = append(caller.positions, visiblePosition(8, 6, 10))
	}

	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "OBAMA REACH", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, &fixtureReporter{})
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if len(caller.controls) <= 120 || len(caller.controls) > 160 {
		t.Fatalf("controls=%d want >120 and <=160", len(caller.controls))
	}
}

func TestEliteAlignVisibleTargetTrackingLossReacquiresIdentityWithoutSteering(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 23)},
		positions: []json.RawMessage{
			visiblePosition(0, -30, 30),
			unknownVisiblePosition(),
			visiblePosition(8, 6, 10),
			visiblePosition(7, 5, 8.6),
			visiblePosition(6, 4, 7.3),
			visiblePosition(5, 3, 5.8),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "LP 298-42", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if len(caller.controls) != 0 {
		t.Fatalf("tracking loss authorized control: %v", caller.controls)
	}
	events := joinEventPhases(reporter.payloads)
	if !contains(events, `RETICLE_TRACKING_LOST_REACQUIRE_IDENTITY`) ||
		strings.Count(events, `"observationMode":"IDENTITY_ACQUISITION"`) != 2 {
		t.Fatalf("events=%s", events)
	}
}

func transientWGCRegionError() error {
	return errors.New("capture OCR text regions Action region: persistent WGC worker region capture: persistent region capture failed: failed to create the region unordered-access view: COM method 8: HRESULT 0x80070057")
}

func loadEliteAlignVisibleTargetPackage(t *testing.T) *Package {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "align-visible-target"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func visibleHeat(state string, percent any) json.RawMessage {
	reason := "RAW_PERCENT_TEXT_CONFIRMED"
	if state == "UNKNOWN" {
		reason = "RAW_PERCENT_TEXT_NOT_CONFIRMED"
	}
	value, _ := json.Marshal(map[string]any{"heat": map[string]any{
		"state": state, "percent": percent, "evidence": map[string]any{"reason": reason},
	}})
	return value
}

func visibleFlightStatus(state, text string) json.RawMessage {
	value, _ := json.Marshal(map[string]any{
		"flightStatus": map[string]any{"state": state},
		"source":       map[string]any{"text": text},
	})
	return value
}

func visiblePosition(x, y, distance float64) json.RawMessage {
	return visiblePositionWithPresentation(x, y, distance, "SOLID")
}

func visiblePositionWithPresentation(x, y, distance float64, presentation string) json.RawMessage {
	value, _ := json.Marshal(map[string]any{"schemaVersion": 1, "target": map[string]any{
		"state": "DETECTED", "referenceX": 960 + x, "referenceY": 540 + y,
		"offsetX": x, "offsetY": y, "centerDistancePixels": distance,
		"reason": "TEST", "presentation": presentation, "occupiedAngularBins": 24, "angularRuns": 8,
		"rawTexts": []string{"ESCAPE", "VECTOR"},
	}, "timing": map[string]any{}, "evidence": map[string]any{"capturedAt": "2026-08-13T01:02:03Z"}})
	return value
}

func unknownVisiblePosition() json.RawMessage {
	value, _ := json.Marshal(map[string]any{"schemaVersion": 1, "target": map[string]any{
		"state": "UNKNOWN", "referenceX": nil, "referenceY": nil,
		"offsetX": nil, "offsetY": nil, "centerDistancePixels": nil,
		"reason": "TARGET_TEXT_NOT_FOUND", "rawTexts": []string{},
	}, "timing": map[string]any{}, "evidence": map[string]any{"capturedAt": "2026-08-13T01:02:03Z"}})
	return value
}

func TestEliteAlignVisibleTargetDoesNotSteerFromUnknownDestination(t *testing.T) {
	caller := &alignVisibleTargetCaller{}
	for index := 0; index < 8; index++ {
		caller.heats = append(caller.heats, visibleHeat("KNOWN", 23))
		caller.positions = append(caller.positions, unknownVisiblePosition())
	}
	reporter := &fixtureReporter{}
	_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "LTT 11244 A 2", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err == nil || !contains(err.Error(), "bounded observation window") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.controls) != 0 {
		t.Fatalf("UNKNOWN target authorized controls: %v", caller.controls)
	}
	if caller.heatIndex != 1 {
		t.Fatalf("destination UNKNOWN window used %d heat calls, want one checkpoint", caller.heatIndex)
	}
	events := joinEventPhases(reporter.payloads)
	if contains(events, `"phase":"SEARCHING"`) || contains(events, `"command":"YAW_`) {
		t.Fatalf("UNKNOWN target emitted a search command: %s", events)
	}
}

func TestEliteAlignVisibleTargetSkipsOneTransientWGCRegionCaptureFailure(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats:     []json.RawMessage{visibleHeat("KNOWN", 23)},
		posErrors: []error{transientWGCRegionError()},
		positions: []json.RawMessage{visiblePosition(8, 6, 10), visiblePosition(8, 6, 10), visiblePosition(8, 6, 10), visiblePosition(8, 6, 10)},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "METZILI", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if !contains(joinEventPhases(reporter.payloads), `TARGET_POSITION_WGC_CAPTURE_RETRY`) || len(caller.controls) != 0 {
		t.Fatalf("events=%s controls=%v", joinEventPhases(reporter.payloads), caller.controls)
	}
}

func TestEliteAlignVisibleTargetFailsSixthTransientWGCRegionCaptureFailure(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 23)},
		posErrors: []error{
			transientWGCRegionError(), transientWGCRegionError(), transientWGCRegionError(),
			transientWGCRegionError(), transientWGCRegionError(), transientWGCRegionError(),
		},
	}
	reporter := &fixtureReporter{}
	_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "METZILI", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err == nil || !contains(err.Error(), "error limit exceeded after five skipped errors") {
		t.Fatalf("error=%v", err)
	}
	if strings.Count(joinEventPhases(reporter.payloads), `TARGET_POSITION_WGC_CAPTURE_RETRY`) != 6 || len(caller.controls) != 0 {
		t.Fatalf("events=%s controls=%v", joinEventPhases(reporter.payloads), caller.controls)
	}
}

func TestEliteAlignVisibleTargetUsesRaisedMidFineDestinationPulse(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 23)},
		positions: []json.RawMessage{
			visiblePosition(0, -30, 30),
			visiblePosition(0, -30, 30),
			visiblePosition(0, -10, 10),
			visiblePosition(0, -9, 9),
			visiblePosition(0, -8, 8),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "LTT 11244 A 2", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if !contains(joinEventPhases(reporter.payloads), `"commandHoldMs":120`) {
		t.Fatalf("events=%s", joinEventPhases(reporter.payloads))
	}
}

func TestEliteAlignVisibleTargetConfirmsFreshTrackAndCapsCoarsePulseToTrackerDomain(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 24)},
		positions: []json.RawMessage{
			visiblePosition(-54, -173, 181.2), // identity hint only
			visiblePosition(-53, -171, 179.0), // fresh local track authorizes control
			visiblePosition(-40, -140, 145.6),
			visiblePosition(8, 6, 10),
			visiblePosition(7, 5, 8.6),
			visiblePosition(6, 4, 7.3),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "OBAMA REACH", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if len(caller.controls) < 1 || caller.controls[0] != "PITCH_UP" {
		t.Fatalf("controls=%v", caller.controls)
	}
	if !slices.Equal(caller.holds, []int64{120, 120}) {
		t.Fatalf("holds=%v", caller.holds)
	}
	events := joinEventPhases(reporter.payloads)
	if !contains(events, `IDENTITY_ACQUIRED_AWAITING_FRESH_RETICLE_TRACK`) ||
		!contains(events, `"observationMode":"RETICLE_TRACKING"`) ||
		!contains(events, `"commandHoldMs":120`) {
		t.Fatalf("events=%s", events)
	}
	if len(caller.positionActions) < 2 || caller.positionActions[0] != "elite-dangerous/supercruise-target-position" || caller.positionActions[1] != "elite-dangerous/supercruise-visible-reticle-position" {
		t.Fatalf("position actions=%v", caller.positionActions)
	}
}

func TestEliteAlignVisibleTargetAdaptsPulseToRecentMotionAndResetsAfterOcclusion(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 25), visibleHeat("KNOWN", 25)},
		positions: []json.RawMessage{
			visiblePosition(-179, -80, 196), // exact identity
			visiblePosition(-180, -80, 197), // first fresh track
			visiblePosition(-176, -80, 193), // 4px response permits 200ms
			visiblePosition(-154, -80, 174), // 22px response can still keep 200ms
			unknownVisiblePosition(),
			visiblePosition(-147, -80, 167), // identity reacquired after the pillar
			visiblePosition(-146, -80, 166), // first fresh track after the gap
			visiblePosition(-129, -76, 150), // wide step keeps the short pulse
			visiblePosition(5, 3, 6),
			visiblePosition(5, 3, 6),
			visiblePosition(5, 3, 6),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "Njulngan", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	want := []int64{120, 200, 200, 120, 120}
	if !slices.Equal(caller.holds, want) {
		t.Fatalf("holds=%v want=%v", caller.holds, want)
	}
	joined := joinEventPhases(reporter.payloads)
	if !contains(joined, `"measuredReticleTravelPixels":4`) || !contains(joined, `RETICLE_TRACKING_LOST_REACQUIRE_IDENTITY`) {
		t.Fatalf("events=%s", joined)
	}
}

func TestEliteAlignVisibleTargetUsesCurrentArcAndLabelThroughOcclusion(t *testing.T) {
	var identity map[string]any
	if err := json.Unmarshal(visiblePosition(-29, -6, 30), &identity); err != nil {
		t.Fatal(err)
	}
	identity["target"].(map[string]any)["labelBounds"] = map[string]int{"left": 969, "top": 510, "right": 1041, "bottom": 521}
	named, err := json.Marshal(identity)
	if err != nil {
		t.Fatal(err)
	}
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 25)},
		positions: []json.RawMessage{
			named,
			visibleArcTrackFixture(t, "SEEDED", 0, -27, "TRACK_SEED_AWAITING_NEXT_CAPTURE"),
			visibleArcTrackFixture(t, "TRACKED", 1, -24, "CURRENT_FRAME_ARC_AND_LABEL_CONFIRMED"),
			visibleArcTrackFixture(t, "UNKNOWN", 2, 0, "TRACK_LABEL_LEADER_DISCONNECTED"),
			visibleArcTrackFixture(t, "TRACKED", 3, -16, "CURRENT_FRAME_ARC_AND_LABEL_CONFIRMED"),
			visibleArcTrackFixture(t, "TRACKED", 4, -8, "CURRENT_FRAME_ARC_AND_LABEL_CONFIRMED"),
			visibleArcTrackFixture(t, "TRACKED", 5, -7, "CURRENT_FRAME_ARC_AND_LABEL_CONFIRMED"),
			visibleArcTrackFixture(t, "TRACKED", 6, -6, "CURRENT_FRAME_ARC_AND_LABEL_CONFIRMED"),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "Njulngan", "stopBeforeAlign": false,
	}, caller, reporter)
	if err != nil || !contains(string(output), `"stableConfirmations":3`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if !slices.Equal(caller.controls, []string{"YAW_LEFT", "YAW_LEFT"}) {
		t.Fatalf("controls=%v; seed and unlinked rim must not authorize steering", caller.controls)
	}
	if caller.positionInputs[1]["seedLabel"] == nil || caller.positionInputs[2]["trackState"] == nil {
		t.Fatalf("track did not receive a label seed followed by retained features")
	}
	for _, actionID := range caller.positionActions[1:] {
		if actionID != "elite-dangerous/track-visible-target-reticle" {
			t.Fatalf("unexpected re-acquisition or algorithm change: %v", caller.positionActions)
		}
	}
	events := joinEventPhases(reporter.payloads)
	if !contains(events, "MULTI_ARC_REOBSERVE_WITHOUT_STEERING") || !contains(events, "TRACK_LABEL_LEADER_DISCONNECTED") ||
		!contains(events, `"algorithm":"MULTI_ARC_PIXEL_FLOW"`) {
		t.Fatalf("missing arc evidence in events: %s", events)
	}
}

func visibleArcTrackFixture(t *testing.T, status string, second, offset int, reason string) json.RawMessage {
	t.Helper()
	var target map[string]any
	if status == "UNKNOWN" {
		target = map[string]any{"state": "UNKNOWN", "referenceX": nil, "referenceY": nil, "offsetX": nil, "offsetY": nil, "centerDistancePixels": nil, "reason": reason}
	} else {
		target = map[string]any{"state": "DETECTED", "referenceX": 960 + offset, "referenceY": 540, "offsetX": offset, "offsetY": 0, "centerDistancePixels": -offset, "reason": reason}
	}
	stamp := time.Date(2026, 8, 13, 1, 2, second, 0, time.UTC).Format(time.RFC3339Nano)
	payload, err := json.Marshal(map[string]any{
		"schemaVersion": 1, "trackStatus": status, "target": target,
		"trackState": map[string]any{"label": []int{47}, "flow": []int{1}},
		"evidence": map[string]any{"algorithm": "MULTI_ARC_PIXEL_FLOW", "capturedAt": stamp, "processId": 1234,
			"radiusPixels": 47, "arcContrast": 173, "labelMatchPermille": 840, "labelTiles": 4,
			"leaderConnected": status != "UNKNOWN", "flowX": 3, "flowY": 0, "flowSupport": 6, "arcCandidates": 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func TestEliteAlignVisibleTargetUsesRaisedNearDestinationYawPulse(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 23)},
		positions: []json.RawMessage{
			visiblePosition(15, 6, 16.2),
			visiblePosition(15, 6, 16.2),
			visiblePosition(8, 6, 10),
			visiblePosition(8, 6, 10),
			visiblePosition(8, 6, 10),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "LTT 11244 A 2", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	events := joinEventPhases(reporter.payloads)
	if !contains(events, `"command":"YAW_RIGHT"`) || !contains(events, `"commandHoldMs":120`) {
		t.Fatalf("events=%s", events)
	}
}

func TestEliteAlignVisibleTargetObservesDestinationBoundaryJitterWithoutSteering(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 23)},
		positions: []json.RawMessage{
			visiblePosition(15, 6, 16.2),
			visiblePosition(15, 6, 16.2),
			visiblePosition(8, 6, 10),
			visiblePosition(11, 7, 13.1),
			visiblePosition(8, 6, 10),
			visiblePosition(8, 6, 10),
			visiblePosition(8, 6, 10),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "LTT 11244 A 2", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if len(caller.controls) != 1 {
		t.Fatalf("boundary jitter authorized controls: %v", caller.controls)
	}
	events := joinEventPhases(reporter.payloads)
	if !contains(events, `CENTER_BOUNDARY_JITTER_TOLERATED`) {
		t.Fatalf("events=%s", events)
	}
}

func TestEliteAlignVisibleTargetAllowsTwoBoundarySamplesOnlyAfterEnteringGate(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 23)},
		positions: []json.RawMessage{
			visiblePosition(15, 6, 16.2),
			visiblePosition(15, 6, 16.2),
			visiblePosition(8, 6, 10),
			visiblePosition(11, 7, 13.1),
			visiblePosition(10, 8, 12.8),
			visiblePosition(8, 6, 10),
			visiblePosition(8, 6, 10),
			visiblePosition(8, 6, 10),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "LTT 11244 A 2", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if len(caller.controls) != 1 {
		t.Fatalf("two post-Gate boundary samples authorized controls: %v", caller.controls)
	}
	if strings.Count(joinEventPhases(reporter.payloads), `CENTER_BOUNDARY_JITTER_TOLERATED`) != 2 {
		t.Fatalf("events=%s", joinEventPhases(reporter.payloads))
	}
}

func TestEliteAlignVisibleTargetCorrectsRepeatedCrossingsOfCenterBoundary(t *testing.T) {
	inside := visiblePosition(8, -8, 11.31)
	outside := visiblePosition(8, -10, 12.81)
	centered := visiblePosition(8, -6, 10)
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 23), visibleHeat("KNOWN", 23)},
		positions: []json.RawMessage{
			inside, inside, outside, inside, outside, inside, outside,
			centered, centered, centered,
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "LTT 11244 A 2", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"stableConfirmations":3`) || !equalStrings(caller.controls, []string{"PITCH_UP"}) {
		t.Fatalf("controls=%v output=%s error=%v", caller.controls, output, err)
	}
	events := joinEventPhases(reporter.payloads)
	if strings.Count(events, `CENTER_BOUNDARY_JITTER_TOLERATED`) != 2 || !contains(events, `CENTER_BOUNDARY_JITTER_BUDGET_EXHAUSTED`) {
		t.Fatalf("events=%s", events)
	}
}

func TestEliteAlignVisibleTargetDoesNotTolerateBoundaryBeforeEnteringGate(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 23)},
		positions: []json.RawMessage{
			visiblePosition(11, 7, 13.1),
			visiblePosition(11, 7, 13.1),
			visiblePosition(10, 8, 12.8),
			visiblePosition(8, 6, 10),
			visiblePosition(8, 6, 10),
			visiblePosition(8, 6, 10),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "LTT 11244 A 2", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if len(caller.controls) != 2 {
		t.Fatalf("pre-Gate boundary samples were tolerated: %v", caller.controls)
	}
	if contains(joinEventPhases(reporter.payloads), `CENTER_BOUNDARY_JITTER_TOLERATED`) {
		t.Fatalf("events=%s", joinEventPhases(reporter.payloads))
	}
}

func TestEliteAlignVisibleTargetRecoversAfterFiveUnknownDestinationHeatSamples(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{
			visibleHeat("UNKNOWN", nil),
			visibleHeat("UNKNOWN", nil),
			visibleHeat("UNKNOWN", nil),
			visibleHeat("UNKNOWN", nil),
			visibleHeat("UNKNOWN", nil),
			visibleHeat("KNOWN", 23),
		},
		positions: []json.RawMessage{
			visiblePosition(8, 6, 10),
			visiblePosition(8, 6, 10),
			visiblePosition(8, 6, 10),
			visiblePosition(8, 6, 10),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "LTT 11244 A 2", "stopBeforeAlign": false, "positionSource": "DESTINATION", "heatPolicy": "STRICT",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	events := joinEventPhases(reporter.payloads)
	if strings.Count(events, `STRICT_HEAT_CHECKPOINT_UNKNOWN`) != 5 || !contains(events, `"heatReason":"RAW_PERCENT_TEXT_NOT_CONFIRMED"`) {
		t.Fatalf("events=%s", events)
	}
	if len(caller.controls) != 0 {
		t.Fatalf("UNKNOWN checkpoint authorized controls: %v", caller.controls)
	}
}

func TestEliteAlignVisibleTargetAllowsBoundedUnknownHeatDuringEscapeCharge(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{
			visibleHeat("KNOWN", 54), visibleHeat("KNOWN", 55),
			visibleHeat("UNKNOWN", nil), visibleHeat("UNKNOWN", nil), visibleHeat("UNKNOWN", nil),
		},
		positions: []json.RawMessage{
			visiblePosition(250, 80, 262), visiblePosition(170, 80, 188), visiblePosition(100, 80, 128),
			visiblePosition(8, 5, 9.4), visiblePosition(7, 4, 8.1),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "ESCAPE VECTOR", "stopBeforeAlign": false, "positionSource": "ESCAPE_VECTOR", "heatPolicy": "ESCAPE_VECTOR_CHARGE",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if !contains(joinEventPhases(reporter.payloads), `HEAT_UNKNOWN_ESCAPE_CHARGE_GRACE:55`) {
		t.Fatalf("events=%s", joinEventPhases(reporter.payloads))
	}
}

func TestEliteAlignVisibleTargetStrictPolicyStillFailsThreeUnknownHeatSamples(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{
			visibleHeat("KNOWN", 54), visibleHeat("UNKNOWN", nil), visibleHeat("UNKNOWN", nil), visibleHeat("UNKNOWN", nil),
		},
		positions: []json.RawMessage{
			visiblePosition(250, 80, 262), visiblePosition(170, 80, 188), visiblePosition(100, 80, 128),
		},
	}
	_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "ESCAPE VECTOR", "stopBeforeAlign": false, "positionSource": "ESCAPE_VECTOR",
	}, caller, &fixtureReporter{})
	if err == nil || !contains(err.Error(), "three consecutive samples") {
		t.Fatalf("error=%v", err)
	}
}

func TestEliteAlignVisibleTargetRejectsSingleFrameHighHeatOutlier(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{
			visibleHeat("KNOWN", 23), visibleHeat("KNOWN", 238), visibleHeat("KNOWN", 23), visibleHeat("KNOWN", 23),
		},
		positions: []json.RawMessage{
			visiblePosition(100, 20, 102), visiblePosition(8, 5, 9.4), visiblePosition(7, 4, 8.1),
		},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "ESCAPE VECTOR", "stopBeforeAlign": false, "positionSource": "ESCAPE_VECTOR",
	}, caller, reporter)
	if err != nil || !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if !contains(joinEventPhases(reporter.payloads), `HIGH_HEAT_AWAITING_CONFIRMATION`) {
		t.Fatalf("events=%s", joinEventPhases(reporter.payloads))
	}
}

func TestEliteAlignVisibleTargetFailsTwoConsecutiveHighHeatSamples(t *testing.T) {
	caller := &alignVisibleTargetCaller{
		heats: []json.RawMessage{visibleHeat("KNOWN", 76), visibleHeat("KNOWN", 77)},
	}
	reporter := &fixtureReporter{}
	_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "LTT 11244 A 2", "stopBeforeAlign": false,
	}, caller, reporter)
	if err == nil || !contains(err.Error(), "confirmed 75 percent") {
		t.Fatalf("error=%v", err)
	}
	if !contains(joinEventPhases(reporter.payloads), `MAX_HEAT_PERCENT_CONFIRMED`) {
		t.Fatalf("events=%s", joinEventPhases(reporter.payloads))
	}
}
