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

type clearHyperspaceOcclusionCaller struct {
	occlusions                []json.RawMessage
	occlusionIndex            int
	compassTargets            []json.RawMessage
	compassIndex              int
	compassCallIndex          int
	compassUnavailableAt      map[int]bool
	onChargingCompass         func()
	heatPercents              []int64
	heatIndex                 int
	heatUnknownAt             map[int]bool
	controls                  []string
	holdOperations            []string
	holdControls              []string
	throttles                 []int64
	supercruiseToggle         int
	statusIndex               int
	lastStatusTime            string
	staleCancelReads          int
	unsafeCharge              bool
	statusFailures            int
	statusFreshness           string
	preventEntry              bool
	visibleAligned            bool
	atFullThrottle            bool
	enteredSupercruise        bool
	entryRequiresFullThrottle bool
	promptEscapeVector        bool
	baselineTarget            json.RawMessage
	enterDuringCancel         bool
	visibleAlignFailures      int
	entryCountdownReads       int
	countdownReadIndex        int
	countdownOverheat         bool
	postEntryOverheatReads    int
	visiblePositionUnknown    bool
	visiblePositionUnknownAt  map[int]bool
	visiblePositionCallCount  int
	visibleAlignmentCalls     int
}

func (c *clearHyperspaceOcclusionCaller) Call(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	switch id {
	case "elite-dangerous/set-throttle":
		percent := inputs["percent"].(int64)
		c.throttles = append(c.throttles, percent)
		c.atFullThrottle = percent == 100
		return json.Marshal(map[string]any{"control": map[int64]string{0: "SetSpeedZero", 100: "SetSpeed100"}[percent]})
	case "elite-dangerous/hyperspace-target-occlusion":
		if c.occlusionIndex >= len(c.occlusions) {
			return nil, errors.New("unexpected obstruction observation")
		}
		result := c.occlusions[c.occlusionIndex]
		c.occlusionIndex++
		return result, nil
	case "elite-dangerous/fixed-supercruise-sphere-separation":
		if inputs["mode"] != "STELLAR_ARRIVAL" {
			return nil, errors.New("existing Supercruise must use the stellar arrival mode")
		}
		return json.RawMessage(`{"schemaVersion":1,"task":"FIXED_SUPERCRUISE_SPHERE_SEPARATION","completed":true,"control":"YAW_LEFT","directionConfirmations":2,"turnPulses":8,"fixedTurnDurationMs":6400,"separationDurationMs":30000,"separationSamples":60,"finalStatusConfirmations":2,"finalSupercruiseConfirmed":true,"finalCommandedThrottle":0,"sampleCount":77,"stellarExit":{"edgeCapturedAt":"edge","clearCapturedAt":"clear","turnPulses":11,"marginPulses":2}}`), nil
	case "elite-dangerous/compass":
		if c.supercruiseToggle%2 == 0 {
			if c.baselineTarget != nil {
				return c.baselineTarget, nil
			}
			return escapeVectorTarget("SOLID", 100, 0, 100), nil
		}
		if c.onChargingCompass != nil {
			c.onChargingCompass()
		}
		callIndex := c.compassCallIndex
		c.compassCallIndex++
		if c.compassUnavailableAt[callIndex] {
			return nil, errors.New("COMPASS_NOT_VISIBLE")
		}
		if c.compassIndex >= len(c.compassTargets) {
			return nil, errors.New("escape vector missing")
		}
		result := c.compassTargets[c.compassIndex]
		c.compassIndex++
		return result, nil
	case "elite-dangerous/escape-vector-visible-position":
		callIndex := c.visiblePositionCallCount
		c.visiblePositionCallCount++
		if c.visiblePositionUnknown || c.visiblePositionUnknownAt[callIndex] {
			return json.RawMessage(`{"schemaVersion":1,"target":{"state":"UNKNOWN","referenceX":null,"referenceY":null,"offsetX":null,"offsetY":null,"centerDistancePixels":null,"reason":"TEST_OUTSIDE_ROI","rawTexts":[]},"timing":{}}`), nil
		}
		return json.RawMessage(`{"schemaVersion":1,"target":{"state":"DETECTED","referenceX":960,"referenceY":540,"offsetX":0,"offsetY":0,"centerDistancePixels":0,"reason":"TEST","rawTexts":["ESCAPE","VECTOR"]},"timing":{}}`), nil
	case "elite-dangerous/align-visible-target":
		c.visibleAlignmentCalls++
		if inputs["heatPolicy"] != "ESCAPE_VECTOR_CHARGE" {
			return nil, errors.New("escape-vector alignment did not request its bounded charge heat policy")
		}
		if c.visibleAlignFailures > 0 {
			c.visibleAlignFailures--
			return nil, errors.New("visible target remained UNKNOWN")
		}
		c.visibleAligned = true
		return json.RawMessage(`{"schemaVersion":1,"task":"ALIGN_VISIBLE_TARGET","completed":true,"targetName":"ESCAPE VECTOR","sampleCount":3,"commandCount":0,"stableConfirmations":3,"finalTarget":{"state":"DETECTED"}}`), nil
	case "elite-dangerous/ship-attitude-control":
		if inputs["holdMs"].(int64) > 1000 {
			return nil, errors.New("attitude pulse exceeds the finite Action contract")
		}
		c.controls = append(c.controls, inputs["control"].(string))
		return json.RawMessage(`{"control":"attitude"}`), nil
	case "elite-dangerous/ship-attitude-hold":
		operation := inputs["operation"].(string)
		c.holdOperations = append(c.holdOperations, operation)
		c.holdControls = append(c.holdControls, inputs["control"].(string))
		return json.RawMessage(`{"leaseId":"key_0123456789abcdef0123456789abcdef","state":"ACTIVE"}`), nil
	case "elite-dangerous/ship-status":
		return json.RawMessage(`{"shipStatus":{"massLock":{"state":"OFF"},"landingGear":{"state":"OFF"},"cargoScoop":{"state":"OFF"}}}`), nil
	case "elite-dangerous/flight-prompt-text":
		return json.RawMessage(`{"schemaVersion":1,"text":"ALIGN WITH ESCAPE VECTOR","confidence":0.99,"evidence":{},"model":{},"timing":{}}`), nil
	case "elite-dangerous/flight-status":
		if !c.promptEscapeVector {
			return json.RawMessage(`{"flightStatus":{"state":"UNKNOWN","known":false}}`), nil
		}
		return json.RawMessage(`{"flightStatus":{"state":"FSD_ESCAPE_VECTOR_REQUIRED","known":true}}`), nil
	case "elite-dangerous/filesystem/status":
		if c.statusFailures > 0 {
			c.statusFailures--
			return nil, errors.New("transient Status launcher failure")
		}
		flags := int64(0)
		if c.enteredSupercruise {
			flags = 16
		} else if c.supercruiseToggle%2 == 1 {
			if c.unsafeCharge {
				flags = 131072 + 1048576
			} else if c.visibleAligned && c.atFullThrottle && c.countdownReadIndex < c.entryCountdownReads {
				flags = 131072
				if c.countdownOverheat {
					flags += 1048576
				}
				c.countdownReadIndex++
			} else if !c.preventEntry && ((c.visibleAligned && c.atFullThrottle) || (c.supercruiseToggle >= 3 && (!c.entryRequiresFullThrottle || c.atFullThrottle) && len(c.compassTargets) > 0 && c.compassIndex >= len(c.compassTargets))) {
				flags = 16
				c.enteredSupercruise = true
			} else {
				flags = 131072
			}
		}
		if flags == 16 && c.postEntryOverheatReads > 0 {
			flags += 1048576
			c.postEntryOverheatReads--
		}
		timestamp := c.lastStatusTime
		if c.supercruiseToggle%2 == 0 && c.staleCancelReads > 0 {
			c.staleCancelReads--
		} else {
			c.statusIndex++
			timestamp = "status-" + string(rune('A'+c.statusIndex))
			c.lastStatusTime = timestamp
		}
		freshness := c.statusFreshness
		if freshness == "" {
			freshness = "CURRENT"
		}
		return json.Marshal(map[string]any{
			"state": "AVAILABLE", "freshness": freshness,
			"source": map[string]any{"sourceTimestamp": timestamp},
			"data":   map[string]any{"Flags": flags, "Flags2": int64(0)},
		})
	case "elite-dangerous/ship-heat":
		if c.heatUnknownAt[c.heatIndex] {
			c.heatIndex++
			return json.RawMessage(`{"heat":{"state":"UNKNOWN","percent":null}}`), nil
		}
		percent := int64(54)
		if c.heatIndex < len(c.heatPercents) {
			percent = c.heatPercents[c.heatIndex]
		}
		c.heatIndex++
		return json.Marshal(map[string]any{"heat": map[string]any{"state": "KNOWN", "percent": percent}})
	case "elite-dangerous/supercruise-control":
		c.supercruiseToggle++
		if c.enterDuringCancel && c.atFullThrottle && c.supercruiseToggle%2 == 0 {
			c.enteredSupercruise = true
		}
		return json.RawMessage(`{"control":"Supercruise"}`), nil
	default:
		return nil, errors.New("unexpected clear-occlusion child Action: " + id)
	}
}

func clearHyperspaceOcclusionObservation(state string, ratio, center float64, control any) json.RawMessage {
	return clearHyperspaceOcclusionObservationWithConfidence(state, ratio, center, 0.5, control)
}

func clearHyperspaceOcclusionObservationWithConfidence(state string, ratio, center, confidence float64, control any) json.RawMessage {
	value, _ := json.Marshal(map[string]any{"occlusion": map[string]any{
		"state": state, "stellarCoverageRatio": ratio, "centerCoverageRatio": center,
		"maximumCellCoverageRatio": ratio, "directionConfidence": confidence, "recommendedControl": control, "safeToCharge": ratio <= 0.005,
	}})
	return value
}

func escapeVectorTarget(presentation string, x, y int64, distance float64) json.RawMessage {
	value, _ := json.Marshal(map[string]any{"target": map[string]any{
		"detected": true, "presentation": presentation, "offsetX": x, "offsetY": y,
		"centerDistancePixels": distance, "centerZone": map[string]any{"inside": distance <= 4},
	}})
	return value
}

func repeatCompassTargets(targets ...json.RawMessage) []json.RawMessage {
	result := make([]json.RawMessage, 0, len(targets)*8)
	for _, target := range targets {
		for range 2 {
			result = append(result, target)
		}
	}
	return result
}

func loadEliteClearHyperspaceOcclusionPackage(t *testing.T) *Package {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "clear-hyperspace-occlusion"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func clearThenCruiseOcclusions() []json.RawMessage {
	values := []json.RawMessage{
		clearHyperspaceOcclusionObservation("BLOCKING", 0.75, 1.0, "PITCH_DOWN"),
		clearHyperspaceOcclusionObservation("CLEAR", 0.08, 0.05, "PITCH_DOWN"),
		clearHyperspaceOcclusionObservation("CLEAR", 0.06, 0.04, "PITCH_DOWN"),
		clearHyperspaceOcclusionObservation("CLEAR", 0.04, 0.03, "PITCH_DOWN"),
	}
	for range 14 {
		values = append(values, clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_DOWN"))
	}
	return values
}

func TestEliteClearHyperspaceOcclusionAlignsEscapeVectorThenEntersSupercruise(t *testing.T) {
	caller := &clearHyperspaceOcclusionCaller{
		occlusions: clearThenCruiseOcclusions(),
		compassTargets: repeatCompassTargets(
			escapeVectorTarget("HOLLOW", -30, 20, 36),
			escapeVectorTarget("SOLID", 18, 9, 20),
			escapeVectorTarget("SOLID", 1, -1, 1.4),
			escapeVectorTarget("SOLID", 1, -1, 1.4),
		),
		heatPercents:   []int64{54, 53, 52, 53, 54, 55},
		heatUnknownAt:  map[int]bool{3: true},
		statusFailures: 1,
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "Aldebaran"}, caller, reporter,
	)
	if err != nil {
		t.Fatalf("%v compassIndex=%d events=%s", err, caller.compassIndex, joinEventPhases(reporter.payloads))
	}
	if caller.heatIndex != 8 {
		t.Fatalf("ship-heat calls=%d, want initial and inter-probe heat confirmations", caller.heatIndex)
	}
	for _, expected := range []string{`"completed":true`, `"escapeVectorDetected":true`, `"escapeVectorAlignmentConfirmations":3`, `"finalSupercruiseConfirmed":true`, `"restoreHyperspaceDestinationRequired":true`} {
		if !contains(string(output), expected) {
			t.Fatalf("missing %s output=%s", expected, output)
		}
	}
	if caller.supercruiseToggle != 3 || !equalInt64s(caller.throttles, []int64{0, 0, 100, 0}) {
		t.Fatalf("toggle=%d throttles=%v", caller.supercruiseToggle, caller.throttles)
	}
	if len(caller.holdControls) < 2 || caller.holdControls[0] != "PITCH_UP" || caller.holdControls[1] != "PITCH_UP" {
		t.Fatalf("prealignment hold controls=%v", caller.holdControls)
	}
	if len(caller.holdOperations) < 2 || caller.holdOperations[0] != "START" || caller.holdOperations[1] != "STOP" {
		t.Fatalf("prealignment segment must own a bounded hold lease, operations=%v", caller.holdOperations)
	}
	joined := joinEventPhases(reporter.payloads)
	for _, phase := range []string{"OBSERVING_FORWARD_VIEW", "COOLING_BEFORE_CHARGE", "PROBING_ESCAPE_VECTOR", "PREALIGNING_ESCAPE_VECTOR", "OBSERVING_POST_PULSE_VIEW", "SUPERCRUISE_ESCAPE", "COMPLETED"} {
		if !contains(joined, `"phase":"`+phase+`"`) {
			t.Fatalf("missing phase %s events=%s", phase, joined)
		}
	}
	for _, evidenceState := range []string{"LIVE_CHARGE", "CACHED_ONE_SHOT", "EXPIRED"} {
		if !contains(joined, `"escapeVectorEvidenceState":"`+evidenceState+`"`) {
			t.Fatalf("missing ephemeral Compass evidence state %s events=%s", evidenceState, joined)
		}
	}
	if !contains(joined, `"phase":"PREALIGNING_ESCAPE_VECTOR"`) || !contains(joined, `"reason":"TURN_SEGMENT_FROM_CACHED_ONE_SHOT_SNAPSHOT"`) {
		t.Fatalf("prealignment pulse must be authorized by one cached snapshot: %s", joined)
	}
	if !contains(joined, `"phase":"ALIGNING_VISIBLE_ESCAPE_VECTOR"`) || !contains(joined, `"reason":"VISIBLE_ESCAPE_VECTOR_ALIGNMENT_COMPLETED"`) {
		t.Fatalf("SOLID plus a detected ROI must hand off to visible-target alignment: %s", joined)
	}
}

func TestEliteClearHyperspaceOcclusionReusesExistingSupercruiseWithoutTogglingFSD(t *testing.T) {
	caller := &clearHyperspaceOcclusionCaller{
		occlusions: []json.RawMessage{
			clearHyperspaceOcclusionObservationWithConfidence("BLOCKING", 0.601224, 0.970663, 0.400021, "YAW_LEFT"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
		},
		enteredSupercruise: true,
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t),
		map[string]any{"targetName": "29 Arietis", "startMode": "SUPERCRUISE"}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`"completed":true`, `"prealignmentProbeCount":0`, `"initialTurnCount":11`, `"entryAlignmentEvidence":"EXISTING_SUPERCRUISE_FIXED_SPHERE_SEPARATION"`, `"fixedOutwardTurnCompleted":true`, `"fixedTurnDurationMs":6400`, `"supercruiseEscapeDurationMs":30000`, `"finalOcclusionState":null`} {
		if !contains(string(output), expected) {
			t.Fatalf("missing %s output=%s", expected, output)
		}
	}
	if caller.supercruiseToggle != 0 {
		t.Fatalf("existing Supercruise mode toggled FSD %d times", caller.supercruiseToggle)
	}
	if caller.occlusionIndex != 0 || len(caller.controls) != 0 || len(caller.holdOperations) != 0 {
		t.Fatalf("existing-Supercruise wrapper must not call legacy coverage CV or own attitude input: occlusion=%d controls=%v holds=%v", caller.occlusionIndex, caller.controls, caller.holdOperations)
	}
	if caller.heatIndex != 0 {
		t.Fatalf("existing-Supercruise clearance must defer numeric heat until parent target alignment, calls=%d", caller.heatIndex)
	}
}

func TestEliteClearHyperspaceOcclusionAcceptsGameEntryWhenFinalCompassCenterFrameIsMissed(t *testing.T) {
	matchingBaseline := escapeVectorTarget("SOLID", 10, 0, 10)
	caller := &clearHyperspaceOcclusionCaller{
		occlusions: clearThenCruiseOcclusions(),
		compassTargets: repeatCompassTargets(
			matchingBaseline,
			escapeVectorTarget("SOLID", 0, 0, 0),
		),
		heatPercents:              []int64{54, 53, 52, 53, 54},
		heatUnknownAt:             map[int]bool{},
		visiblePositionUnknown:    true,
		entryRequiresFullThrottle: true,
		promptEscapeVector:        true,
		baselineTarget:            matchingBaseline,
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "Aldebaran"}, caller, reporter,
	)
	if err != nil {
		t.Fatalf("game-confirmed Supercruise entry must win the disappearing Compass race: %v events=%s", err, joinEventPhases(reporter.payloads))
	}
	for _, expected := range []string{`"escapeVectorAlignmentConfirmations":0`, `"entryAlignmentEvidence":"GAME_SUPERCRUISE_TRANSITION"`, `"finalSupercruiseConfirmed":true`} {
		if !contains(string(output), expected) {
			t.Fatalf("missing %s output=%s", expected, output)
		}
	}
	if !contains(joinEventPhases(reporter.payloads), `"reason":"GAME_SUPERCRUISE_ENTRY_CONFIRMED_ALIGNMENT"`) {
		t.Fatalf("missing game-entry alignment event: %s", joinEventPhases(reporter.payloads))
	}
	if !contains(joinEventPhases(reporter.payloads), `"reason":"PROMPT_OWNERSHIP_CONFIRMED:FSD_ESCAPE_VECTOR_REQUIRED"`) {
		t.Fatalf("matching Compass geometry must use the OCR prompt ownership Gate: %s", joinEventPhases(reporter.payloads))
	}
}

func TestEliteClearHyperspaceOcclusionUsesFixedCoarseDirectionForHollowProbe(t *testing.T) {
	occlusions := []json.RawMessage{}
	for range 10 {
		occlusions = append(occlusions, clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_DOWN"))
	}
	caller := &clearHyperspaceOcclusionCaller{
		occlusions: occlusions,
		compassTargets: repeatCompassTargets(
			escapeVectorTarget("HOLLOW", -2, -5, 5.4),
			escapeVectorTarget("SOLID", 0, 0, 0),
			escapeVectorTarget("SOLID", 0, 0, 0),
		),
		heatPercents:  []int64{54, 53, 52, 54, 53, 52, 51, 52},
		heatUnknownAt: map[int]bool{},
	}
	reporter := &fixtureReporter{}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "Aldebaran"}, caller, reporter,
	)
	if err != nil {
		t.Fatalf("%v controls=%v events=%s", err, caller.controls, joinEventPhases(reporter.payloads))
	}
	if len(caller.holdControls) < 1 || caller.holdControls[0] != "PITCH_UP" {
		t.Fatalf("hold controls=%v, want fixed coarse PITCH_UP for rear projection", caller.holdControls)
	}
	if contains(joinEventPhases(reporter.payloads), `"reason":"UNSAFE_TRIAL_ROLLED_BACK"`) {
		t.Fatalf("CV must not override Escape Vector direction: %s", joinEventPhases(reporter.payloads))
	}
}

func TestEliteClearHyperspaceOcclusionDoesNotRepeatFullCoarseHollowSegment(t *testing.T) {
	caller := &clearHyperspaceOcclusionCaller{
		occlusions: clearThenCruiseOcclusions(),
		compassTargets: repeatCompassTargets(
			escapeVectorTarget("HOLLOW", 8, 20, 21.5),
			escapeVectorTarget("HOLLOW", 8, 6, 10),
			escapeVectorTarget("SOLID", 0, 0, 0),
		),
		heatPercents:              []int64{23, 23, 23, 25, 27, 29, 31, 33, 35},
		heatUnknownAt:             map[int]bool{},
		entryRequiresFullThrottle: true,
	}
	reporter := &fixtureReporter{}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "LTT 11244 A 2"}, caller, reporter,
	)
	if err != nil {
		t.Fatalf("%v events=%s", err, joinEventPhases(reporter.payloads))
	}

	holds := []int64{}
	reasons := []string{}
	for _, payload := range reporter.payloads {
		var event map[string]any
		if err := json.Unmarshal(payload, &event); err != nil {
			t.Fatal(err)
		}
		if event["phase"] != "PREALIGNING_ESCAPE_VECTOR" {
			continue
		}
		holds = append(holds, int64(event["commandHoldMs"].(float64)))
		reasons = append(reasons, event["reason"].(string))
	}
	if !equalInt64s(holds, []int64{3000, 700}) {
		t.Fatalf("prealignment holds=%v, want one coarse segment then one bounded HOLLOW follow-up", holds)
	}
	if reasons[1] != "HOLLOW_FOLLOWUP_BOUNDED_SEGMENT" {
		t.Fatalf("prealignment reasons=%v", reasons)
	}
}

func TestEliteClearHyperspaceOcclusionRetriesOneFullyMissedFlashingProbe(t *testing.T) {
	unavailable := map[int]bool{}
	for index := range 16 {
		unavailable[index] = true
	}
	caller := &clearHyperspaceOcclusionCaller{
		occlusions: clearThenCruiseOcclusions(),
		compassTargets: repeatCompassTargets(
			escapeVectorTarget("SOLID", 5, -4, 6.403),
			escapeVectorTarget("SOLID", 0, 0, 0),
		),
		compassUnavailableAt:      unavailable,
		heatPercents:              []int64{23, 23, 23, 25, 27, 29, 31, 33, 35, 37},
		heatUnknownAt:             map[int]bool{},
		entryRequiresFullThrottle: true,
		visiblePositionUnknown:    true,
	}
	reporter := &fixtureReporter{}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "LTT 11244 A 2"}, caller, reporter,
	)
	if err != nil {
		t.Fatalf("one fully missed flashing probe must consume bounded budget and recover: %v events=%s", err, joinEventPhases(reporter.payloads))
	}
	joined := joinEventPhases(reporter.payloads)
	if !contains(joined, `"reason":"PREALIGN_OWNERSHIP_NOT_CONFIRMED_RETRY"`) {
		t.Fatalf("missing explicit missed-probe retry evidence: %s", joined)
	}
	if !contains(joined, `"phase":"PREALIGNING_ESCAPE_VECTOR"`) || !contains(joined, `"commandHoldMs":300`) {
		t.Fatalf("a 6.4-pixel SOLID correction must use the fine 300 ms segment: %s", joined)
	}
}

func TestEliteClearHyperspaceOcclusionCapsSlowCompassProbeByElapsedHeatBudget(t *testing.T) {
	now := time.Unix(1, 0)
	caller := &clearHyperspaceOcclusionCaller{
		occlusions: clearThenCruiseOcclusions(),
		compassTargets: repeatCompassTargets(
			escapeVectorTarget("SOLID", 5, -4, 6.403),
			escapeVectorTarget("SOLID", 0, 0, 0),
		),
		compassUnavailableAt:      map[int]bool{0: true, 1: true, 2: true},
		heatPercents:              []int64{51, 51, 51, 51, 51, 51, 51, 51, 51, 51},
		visiblePositionUnknown:    true,
		entryRequiresFullThrottle: true,
	}
	caller.onChargingCompass = func() {
		now = now.Add(1300 * time.Millisecond)
	}
	reporter := &fixtureReporter{}
	runner := Runner{
		Now: func() time.Time { return now },
		Sleep: func(_ context.Context, duration time.Duration) error {
			now = now.Add(duration)
			return nil
		},
	}
	_, err := runner.Run(context.Background(), loadEliteClearHyperspaceOcclusionPackage(t),
		map[string]any{"targetName": "Seddon Terminal"}, caller, reporter)
	if err != nil {
		t.Fatal(err)
	}
	eventsBeforeCancel := joinEventPhases(reporter.payloads)
	eventsBeforeCancel, _, _ = strings.Cut(eventsBeforeCancel, "PREALIGN_OWNERSHIP_NOT_CONFIRMED_RETRY")
	if !contains(eventsBeforeCancel, "PREALIGN_CHARGE_WINDOW_ELAPSED") ||
		strings.Count(eventsBeforeCancel, "COMPASS_SAMPLE_UNAVAILABLE") != 3 {
		t.Fatalf("first probe did not close after the three slow observations: %s", eventsBeforeCancel)
	}
}

func TestEliteClearHyperspaceOcclusionFallsBackWhenVisibleHandoffTurnsUnknown(t *testing.T) {
	caller := &clearHyperspaceOcclusionCaller{
		occlusions: clearThenCruiseOcclusions(),
		compassTargets: repeatCompassTargets(
			escapeVectorTarget("HOLLOW", -30, 20, 36),
			escapeVectorTarget("SOLID", 18, 9, 20),
			escapeVectorTarget("SOLID", 1, -1, 1.4),
		),
		heatPercents:              []int64{54, 53, 52, 53, 54, 55, 56},
		heatUnknownAt:             map[int]bool{},
		visibleAlignFailures:      1,
		entryRequiresFullThrottle: true,
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "Aldebaran"}, caller, reporter,
	)
	if err != nil {
		t.Fatalf("tentative visible handoff must fall back to Compass probes: %v events=%s", err, joinEventPhases(reporter.payloads))
	}
	if !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s", output)
	}
	if !contains(joinEventPhases(reporter.payloads), `VISIBLE_ESCAPE_VECTOR_ALIGNMENT_FAILED_FALLING_BACK_TO_COMPASS`) {
		t.Fatalf("missing visible-handoff fallback event: %s", joinEventPhases(reporter.payloads))
	}
}

func TestEliteClearHyperspaceOcclusionRequiresStableVisibleHandoffAndEscalatesStagnantFineSegment(t *testing.T) {
	caller := &clearHyperspaceOcclusionCaller{
		occlusions: clearThenCruiseOcclusions(),
		compassTargets: repeatCompassTargets(
			escapeVectorTarget("SOLID", -2, -4, 4.472),
			escapeVectorTarget("SOLID", -2, -4, 4.472),
			escapeVectorTarget("SOLID", 0, 0, 0),
		),
		heatPercents:              []int64{54, 53, 52, 53, 54, 53, 52, 51, 52},
		heatUnknownAt:             map[int]bool{},
		visiblePositionUnknownAt:  map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true},
		entryRequiresFullThrottle: true,
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "Aldebaran"}, caller, reporter,
	)
	if err != nil {
		t.Fatalf("%v events=%s", err, joinEventPhases(reporter.payloads))
	}
	if caller.visibleAlignmentCalls != 1 {
		t.Fatalf("visible alignment calls=%d, one-frame detections must not start the child", caller.visibleAlignmentCalls)
	}
	joined := joinEventPhases(reporter.payloads)
	if !contains(joined, `"reason":"VISIBLE_ESCAPE_VECTOR_ROI_NOT_STABLE:0:ATTEMPTS:3"`) {
		t.Fatalf("missing unstable handoff evidence: %s", joined)
	}
	if !contains(joined, `"reason":"DISTANCE_STAGNATION_RECOVERY_SEGMENT"`) || !contains(joined, `"commandHoldMs":600`) {
		t.Fatalf("missing stagnant fine-segment escalation: %s", joined)
	}
	for _, expected := range []string{
		`"schemaVersion":9`,
		`"prealignmentProbeCount":3`,
		`"prealignmentTurnCount":2`,
		`"visibleHandoffAttemptCount":1`,
		`"visibleHandoffFailureCount":0`,
	} {
		if !contains(string(output), expected) {
			t.Fatalf("missing %s output=%s", expected, output)
		}
	}
}

func TestEliteClearHyperspaceOcclusionCancelsUnsafeCharge(t *testing.T) {
	caller := &clearHyperspaceOcclusionCaller{
		occlusions:       clearThenCruiseOcclusions()[:8],
		heatPercents:     []int64{54, 53, 52},
		unsafeCharge:     true,
		staleCancelReads: 2,
	}
	reporter := &fixtureReporter{}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "Aldebaran"}, caller, reporter,
	)
	if err == nil || !contains(err.Error(), "prealignment probe crossed a Status safety gate") {
		t.Fatalf("error=%v", err)
	}
	if caller.heatIndex != 3 {
		t.Fatalf("ship-heat calls=%d, want no synchronous OCR after charge starts", caller.heatIndex)
	}
	if caller.supercruiseToggle != 2 {
		t.Fatalf("Supercruise toggles=%d, want start plus cancel", caller.supercruiseToggle)
	}
	if !contains(joinEventPhases(reporter.payloads), `"phase":"CANCELLING_CHARGE"`) {
		t.Fatalf("missing cancellation event: %s", joinEventPhases(reporter.payloads))
	}
	if !contains(joinEventPhases(reporter.payloads), `"reason":"WAITING_POST_CANCEL_STATUS"`) {
		t.Fatalf("stale post-cancel Status was not rejected: %s", joinEventPhases(reporter.payloads))
	}
}

func TestEliteClearHyperspaceOcclusionCancelsAtLocalVisualHeatGate(t *testing.T) {
	caller := &clearHyperspaceOcclusionCaller{
		occlusions: clearThenCruiseOcclusions()[:8],
		compassTargets: repeatCompassTargets(
			escapeVectorTarget("SOLID", 0, 0, 0),
			escapeVectorTarget("HOLLOW", -30, 20, 36),
			escapeVectorTarget("SOLID", 18, 9, 20),
			escapeVectorTarget("SOLID", 1, -1, 1.4),
		),
		heatPercents: []int64{54, 53, 52, 54, 55, 56, 160},
		preventEntry: true,
	}
	reporter := &fixtureReporter{}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "Aldebaran"}, caller, reporter,
	)
	if err == nil || !contains(err.Error(), "cancelled by the local visual heat gate") {
		t.Fatalf("error=%v", err)
	}
	if caller.supercruiseToggle != 2 || caller.heatIndex != 7 {
		t.Fatalf("toggles=%d heatCalls=%d", caller.supercruiseToggle, caller.heatIndex)
	}
	if !contains(joinEventPhases(reporter.payloads), `"reason":"CHARGE_HEAT_GATE"`) {
		t.Fatalf("missing heat cancellation event: %s", joinEventPhases(reporter.payloads))
	}
}

func TestEliteClearHyperspaceOcclusionAllowsOverheatFlagBelowCountdownHeatLimit(t *testing.T) {
	caller := &clearHyperspaceOcclusionCaller{
		occlusions: clearThenCruiseOcclusions(),
		compassTargets: repeatCompassTargets(
			escapeVectorTarget("SOLID", 0, 0, 0),
		),
		heatPercents:        []int64{54, 53, 52, 54, 159, 159},
		entryCountdownReads: 2,
		countdownOverheat:   true,
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "Aldebaran"}, caller, reporter,
	)
	if err != nil {
		t.Fatalf("countdown heat below 160 must remain allowed: %v events=%s", err, joinEventPhases(reporter.payloads))
	}
	if !contains(string(output), `"completed":true`) {
		t.Fatalf("output=%s", output)
	}
	joined := joinEventPhases(reporter.payloads)
	if !contains(joined, `"phase":"CHECKING_COUNTDOWN_HEAT"`) || !contains(joined, `"heatPercent":159`) || !contains(joined, `"overHeating":true`) {
		t.Fatalf("missing tolerant countdown heat evidence: %s", joined)
	}
}

func TestEliteClearHyperspaceOcclusionAcceptsPersistentStatusBaseline(t *testing.T) {
	caller := &clearHyperspaceOcclusionCaller{
		occlusions: clearThenCruiseOcclusions(),
		compassTargets: repeatCompassTargets(
			escapeVectorTarget("SOLID", 0, 0, 0),
			escapeVectorTarget("SOLID", 0, 0, 0),
		),
		heatPercents:    []int64{54, 53, 52, 53},
		statusFreshness: "STALE",
	}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "Aldebaran"}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
}

func TestEliteClearHyperspaceOcclusionCancelsAfterThreeUnknownChargeHeatSamples(t *testing.T) {
	caller := &clearHyperspaceOcclusionCaller{
		occlusions: clearThenCruiseOcclusions()[:8],
		compassTargets: repeatCompassTargets(
			escapeVectorTarget("SOLID", 0, 0, 0),
			escapeVectorTarget("SOLID", 18, 9, 20),
			escapeVectorTarget("SOLID", 12, 6, 13.4),
			escapeVectorTarget("SOLID", 8, 4, 8.9),
			escapeVectorTarget("SOLID", 7, 4, 8.1),
			escapeVectorTarget("SOLID", 6, 3, 6.7),
		),
		heatPercents:           []int64{54, 53, 52},
		heatUnknownAt:          map[int]bool{6: true, 7: true, 8: true},
		preventEntry:           true,
		visiblePositionUnknown: true,
	}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "Aldebaran"}, caller, &fixtureReporter{},
	)
	if err == nil || !contains(err.Error(), "cancelled by the local visual heat gate") {
		t.Fatalf("error=%v", err)
	}
	if caller.heatIndex != 9 || caller.supercruiseToggle != 4 {
		t.Fatalf("heatCalls=%d toggles=%d", caller.heatIndex, caller.supercruiseToggle)
	}
}

func TestEliteClearHyperspaceOcclusionLetsGameEntryWinHeatCancellationRace(t *testing.T) {
	caller := &clearHyperspaceOcclusionCaller{
		occlusions: clearThenCruiseOcclusions(),
		compassTargets: repeatCompassTargets(
			escapeVectorTarget("SOLID", 0, 0, 0),
			escapeVectorTarget("SOLID", 18, 9, 20),
			escapeVectorTarget("SOLID", 12, 6, 13.4),
			escapeVectorTarget("SOLID", 8, 4, 8.9),
			escapeVectorTarget("SOLID", 7, 4, 8.1),
			escapeVectorTarget("SOLID", 6, 3, 6.7),
		),
		heatPercents:           []int64{54, 53, 52},
		heatUnknownAt:          map[int]bool{6: true, 7: true, 8: true},
		preventEntry:           true,
		visiblePositionUnknown: true,
		enterDuringCancel:      true,
		postEntryOverheatReads: 8,
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "Aldebaran"}, caller, reporter,
	)
	if err != nil {
		t.Fatalf("game-confirmed Supercruise must win the local heat cancellation race: %v events=%s", err, joinEventPhases(reporter.payloads))
	}
	if !contains(string(output), `"entryAlignmentEvidence":"GAME_SUPERCRUISE_TRANSITION"`) {
		t.Fatalf("output=%s", output)
	}
	events := joinEventPhases(reporter.payloads)
	if !contains(events, `"reason":"GAME_SUPERCRUISE_ENTRY_WON_CANCELLATION_RACE"`) ||
		!contains(events, "RESTORED_OUTWARD_THROTTLE_AFTER_ENTRY_RACE") ||
		!contains(events, "OVERHEATING_CONTINUING_CONFIRMED_OUTWARD_FLIGHT") {
		t.Fatalf("missing cancellation-race event: %s", joinEventPhases(reporter.payloads))
	}
	if !equalInt64s(caller.throttles, []int64{0, 0, 100, 0, 100, 0}) {
		t.Fatalf("expected confirmation of outward throttle after cancellation raced entry: %v", caller.throttles)
	}
}

func TestEliteClearHyperspaceOcclusionKeepsAlignedEscapeMovingInOverheat(t *testing.T) {
	for _, tc := range []struct {
		name            string
		overheating     int
		wantDurationMs  int
		wantLastCommand int64
	}{
		{name: "cooling needs several extra seconds", overheating: 37, wantDurationMs: 36000, wantLastCommand: 0},
		{name: "cooling remains unconfirmed", overheating: 100, wantLastCommand: 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &clearHyperspaceOcclusionCaller{
				occlusions: clearThenCruiseOcclusions(),
				compassTargets: repeatCompassTargets(
					escapeVectorTarget("SOLID", 0, 0, 0),
				),
				heatPercents:           []int64{51, 51, 51, 59},
				postEntryOverheatReads: tc.overheating,
			}
			reporter := &fixtureReporter{}
			output, err := (Runner{Sleep: immediateSleep}).Run(
				context.Background(), loadEliteClearHyperspaceOcclusionPackage(t),
				map[string]any{"targetName": "Seddon Terminal"}, caller, reporter,
			)
			if tc.wantDurationMs > 0 {
				var result struct {
					SupercruiseEscapeDurationMs int
				}
				if err != nil || json.Unmarshal(output, &result) != nil ||
					result.SupercruiseEscapeDurationMs != tc.wantDurationMs {
					t.Fatalf("expected continued outward flight after nominal separation: output=%s error=%v", output, err)
				}
			} else if err == nil || !contains(err.Error(), "outward throttle remains commanded") {
				t.Fatalf("expected continued-flight handoff after the cooling budget: output=%s error=%v", output, err)
			}
			if caller.throttles[len(caller.throttles)-1] != tc.wantLastCommand {
				t.Fatalf("throttles=%v final command=%d", caller.throttles, tc.wantLastCommand)
			}
		})
	}
}

func TestEliteClearHyperspaceOcclusionChecksTheLastProbeCorrection(t *testing.T) {
	var targets []json.RawMessage
	for delta := int64(20); delta >= 6; delta -= 2 {
		targets = append(targets, escapeVectorTarget("SOLID", delta, 0, float64(delta)))
	}
	centered := escapeVectorTarget("SOLID", 0, 0, 0)
	targets = append(targets, centered)
	caller := &clearHyperspaceOcclusionCaller{
		occlusions:                clearThenCruiseOcclusions(),
		compassTargets:            append(repeatCompassTargets(targets...), centered),
		entryRequiresFullThrottle: true,
		visiblePositionUnknown:    true,
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t),
		map[string]any{"targetName": "Seddon Terminal"}, caller, reporter,
	)
	if err != nil || !contains(string(output), `"prealignmentProbeCount":9`) ||
		!contains(string(output), `"prealignmentTurnCount":8`) ||
		!contains(joinEventPhases(reporter.payloads), "FINAL_PULSE_CONFIRMATION") {
		t.Fatalf("did not verify eighth correction: output=%s error=%v", output, err)
	}
}

func TestEliteClearHyperspaceOcclusionFailsClosedWhenEscapeVectorNeverAppears(t *testing.T) {
	caller := &clearHyperspaceOcclusionCaller{
		occlusions:   clearThenCruiseOcclusions()[:8],
		heatPercents: []int64{54, 53, 52},
	}
	reporter := &fixtureReporter{}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "Aldebaran"}, caller, reporter,
	)
	if err == nil || !contains(err.Error(), "did not become a centered front marker within bounded short-charge probes") {
		t.Fatalf("error=%v", err)
	}
	if caller.supercruiseToggle != 16 {
		t.Fatalf("Supercruise toggles=%d, want eight bounded probes with explicit cancellation", caller.supercruiseToggle)
	}
}

func TestEliteClearHyperspaceOcclusionUsesDirectSupercruiseWhenNoEscapeVectorOwnsCompass(t *testing.T) {
	partial := clearHyperspaceOcclusionObservation("PARTIAL", 0.02, 0, "PITCH_UP")
	clear := clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP")
	caller := &clearHyperspaceOcclusionCaller{
		occlusions:     []json.RawMessage{partial, partial, clear, clear, clear, clear, clear, clear, clear, clear, clear},
		baselineTarget: escapeVectorTarget("SOLID", 0, -4, 4),
		compassTargets: repeatCompassTargets(
			escapeVectorTarget("SOLID", 0, -4, 4),
			escapeVectorTarget("SOLID", 0, -4, 4),
			escapeVectorTarget("SOLID", 0, -4, 4),
			escapeVectorTarget("SOLID", 0, -4, 4),
			escapeVectorTarget("SOLID", 0, -4, 4),
			escapeVectorTarget("SOLID", 0, -4, 4),
			escapeVectorTarget("SOLID", 0, -4, 4),
			escapeVectorTarget("SOLID", 0, -4, 4),
			escapeVectorTarget("SOLID", 0, -4, 4),
			escapeVectorTarget("SOLID", 0, -4, 4),
			escapeVectorTarget("SOLID", 0, -4, 4),
			escapeVectorTarget("SOLID", 0, -4, 4),
			escapeVectorTarget("SOLID", 0, -4, 4),
			escapeVectorTarget("SOLID", 0, -4, 4),
			escapeVectorTarget("SOLID", 0, -4, 4),
			escapeVectorTarget("SOLID", 0, -4, 4),
		),
		heatPercents: []int64{24, 24, 24, 24, 24, 24, 24, 24},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "87 Mu Ceti"}, caller, reporter,
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`"completed":true`, `"escapeVectorDetected":false`, `"entryAlignmentEvidence":"DIRECT_SUPERCRUISE_CLEAR_HEADING"`, `"finalSupercruiseConfirmed":true`} {
		if !contains(string(output), expected) {
			t.Fatalf("output=%s missing %s", output, expected)
		}
	}
	if len(caller.controls) != 1 || caller.controls[0] != "PITCH_UP" {
		t.Fatalf("direct clearance controls=%v", caller.controls)
	}
	if !contains(joinEventPhases(reporter.payloads), `"reason":"DIRECT_SUPERCRUISE_ENTRY_CONFIRMED"`) {
		t.Fatalf("missing direct entry evidence: %s", joinEventPhases(reporter.payloads))
	}
}

func TestEliteClearHyperspaceOcclusionRetainsTimelyCompassEvidenceWhenProbeExpires(t *testing.T) {
	for _, tc := range []struct {
		name        string
		compassTime time.Duration
		wantDirect  bool
	}{
		{name: "stable marker before deadline", compassTime: 800 * time.Millisecond, wantDirect: true},
		{name: "only late marker", compassTime: 3600 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Unix(1, 0)
			marker := escapeVectorTarget("HOLLOW", 10, 18, 20.6)
			caller := &clearHyperspaceOcclusionCaller{
				occlusions:                clearThenCruiseOcclusions(),
				baselineTarget:            marker,
				compassTargets:            repeatCompassTargets(marker, marker, marker, marker),
				heatPercents:              []int64{24, 24, 24, 24, 24, 24, 24, 24, 24},
				entryRequiresFullThrottle: true,
				onChargingCompass:         func() { now = now.Add(tc.compassTime) },
			}
			reporter := &fixtureReporter{}
			runner := Runner{Now: func() time.Time { return now }, Sleep: func(_ context.Context, duration time.Duration) error {
				now = now.Add(duration)
				return nil
			}}
			output, err := runner.Run(context.Background(), loadEliteClearHyperspaceOcclusionPackage(t),
				map[string]any{"targetName": "Qi Yomisii"}, caller, reporter)
			events := joinEventPhases(reporter.payloads)
			if !contains(events, "PREALIGN_CHARGE_WINDOW_ELAPSED") {
				t.Fatalf("test never reached the charge deadline: %v", err)
			}
			if tc.wantDirect {
				if err != nil || caller.supercruiseToggle != 5 || !contains(string(output), "DIRECT_SUPERCRUISE_CLEAR_HEADING") {
					t.Fatalf("output=%s err=%v toggles=%d", output, err, caller.supercruiseToggle)
				}
			} else if err == nil || contains(events, "DIRECT_SUPERCRUISE_ENTRY_CONFIRMED") || slices.Contains(caller.throttles, 100) {
				t.Fatalf("late marker authorized flight: output=%s err=%v throttles=%v", output, err, caller.throttles)
			}
		})
	}
}

func TestEliteClearHyperspaceOcclusionToleratesFlashingCompassSamples(t *testing.T) {
	occlusions := []json.RawMessage{}
	for range 8 {
		occlusions = append(occlusions, clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_DOWN"))
	}
	caller := &clearHyperspaceOcclusionCaller{
		occlusions: occlusions,
		compassTargets: repeatCompassTargets(
			escapeVectorTarget("SOLID", 0, 0, 0),
			escapeVectorTarget("SOLID", 0, 0, 0),
		),
		compassUnavailableAt: map[int]bool{0: true, 2: true, 4: true, 6: true},
		heatPercents:         []int64{54, 53, 52, 53},
	}
	reporter := &fixtureReporter{}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "Aldebaran"}, caller, reporter,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(joinEventPhases(reporter.payloads), `COMPASS_SAMPLE_UNAVAILABLE`) {
		t.Fatalf("missing flashing Compass evidence: %s", joinEventPhases(reporter.payloads))
	}
}

func TestEliteClearHyperspaceOcclusionAcceptsStableEdgeOnlyPartialInitialHeading(t *testing.T) {
	caller := &clearHyperspaceOcclusionCaller{
		occlusions: []json.RawMessage{
			clearHyperspaceOcclusionObservation("BLOCKING", 0.75, 1.0, "PITCH_DOWN"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.004, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.003, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.002, 0, "PITCH_UP"),
			clearHyperspaceOcclusionObservation("CLEAR", 0.001, 0, "PITCH_UP"),
		},
		compassTargets: repeatCompassTargets(
			escapeVectorTarget("SOLID", 0, 0, 0),
			escapeVectorTarget("SOLID", 0, 0, 0),
		),
		heatPercents: []int64{54, 53, 52},
	}
	// The cruise tail needs six periodic and one final CLEAR observations.
	for range 7 {
		caller.occlusions = append(caller.occlusions, clearHyperspaceOcclusionObservation("CLEAR", 0.01, 0, "PITCH_UP"))
	}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteClearHyperspaceOcclusionPackage(t), map[string]any{"targetName": "Aldebaran"}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.controls) != 0 {
		t.Fatalf("forward-view CV must remain diagnostic-only, controls=%v", caller.controls)
	}
}
