package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

type fixedSupercruiseSphereSeparationCaller struct {
	spheres       []map[string]any
	sphereIndex   int
	limbs         []map[string]any
	limbIndex     int
	statusIndex   int
	overheatAt    int
	chargeAt      int
	leaveCruiseAt int
	controls      []string
	vectorOps     []string
	throttles     []int
	pulsesAtFull  int
	onCall        func(string, map[string]any)
}

func (c *fixedSupercruiseSphereSeparationCaller) Call(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	if c.onCall != nil {
		c.onCall(id, inputs)
	}
	switch id {
	case "elite-dangerous/filesystem/status":
		callIndex := c.statusIndex
		c.statusIndex++
		flags := int64(16)
		flags2 := int64(0)
		if c.overheatAt >= 0 && callIndex == c.overheatAt {
			flags += 1048576
		}
		if c.chargeAt >= 0 && callIndex == c.chargeAt {
			flags += 131072
		}
		if c.leaveCruiseAt >= 0 && callIndex == c.leaveCruiseAt {
			flags -= 16
		}
		return json.Marshal(map[string]any{
			"state":     "AVAILABLE",
			"freshness": "CURRENT",
			"source":    map[string]any{"sourceTimestamp": "status-" + string(rune('A'+callIndex))},
			"data":      map[string]any{"Flags": flags, "Flags2": flags2},
		})
	case "elite-dangerous/supercruise-sphere-direction":
		if inputs["mode"] == "STELLAR_LIMB" {
			if c.limbIndex >= len(c.limbs) {
				return nil, errors.New("unexpected stellar limb observation")
			}
			limb := c.limbs[c.limbIndex]
			if limb["capturedAt"] == nil {
				limb["capturedAt"] = "limb-" + string(rune('A'+c.limbIndex))
			}
			limb["firstCapturedAt"] = limb["capturedAt"]
			c.limbIndex++
			return json.Marshal(map[string]any{"stellarLimb": limb})
		}
		if c.sphereIndex >= len(c.spheres) {
			return nil, errors.New("unexpected sphere observation")
		}
		result := c.spheres[c.sphereIndex]
		result["evidence"] = map[string]any{"capturedAt": "sphere-" + string(rune('A'+c.sphereIndex))}
		c.sphereIndex++
		return json.Marshal(result)
	case "elite-dangerous/set-throttle":
		percent, ok := inputs["percent"].(int64)
		if !ok {
			return nil, errors.New("throttle percent is not an integer")
		}
		c.throttles = append(c.throttles, int(percent))
		if percent == 100 {
			c.pulsesAtFull = len(c.controls)
		}
		return json.Marshal(map[string]any{"control": map[int64]string{0: "SetSpeedZero", 100: "SetSpeed100"}[percent]})
	case "elite-dangerous/ship-attitude-control":
		control := inputs["control"].(string)
		c.controls = append(c.controls, control)
		return json.Marshal(map[string]any{"control": control, "holdMs": inputs["holdMs"]})
	case "elite-dangerous/ship-attitude-vector-hold":
		operation := inputs["operation"].(string)
		control := inputs["control"].(string)
		c.vectorOps = append(c.vectorOps, operation+":"+control)
		if operation == "START" {
			c.controls = append(c.controls, control)
			return json.RawMessage(`{"operation":"STARTED","control":"PITCH_UP_YAW_RIGHT","leaseId":"fixture-lease"}`), nil
		}
		return json.Marshal(map[string]any{"operation": "STOPPED", "control": control, "leaseId": inputs["leaseId"]})
	default:
		return nil, errors.New("unexpected fixed sphere-separation child Action: " + id)
	}
}

func loadEliteFixedSupercruiseSphereSeparationPackage(t *testing.T) *Package {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "fixed-supercruise-sphere-separation"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func fixedSeparationDetectedSphere(control string) map[string]any {
	return map[string]any{
		"sphere": map[string]any{
			"state": "DETECTED", "centerX": 1100.0, "centerY": 500.0,
			"radiusPixels": 500.0, "signedLimbClearancePixels": -120.0,
			"confidencePermille": int64(850),
		},
		"direction": map[string]any{"state": "READY", "control": control, "reason": "fixture"},
	}
}

func fixedSeparationAbsentSphere() map[string]any {
	return map[string]any{
		"sphere": map[string]any{
			"state": "ABSENT", "centerX": nil, "centerY": nil,
			"radiusPixels": nil, "signedLimbClearancePixels": nil,
			"confidencePermille": int64(0),
		},
		"direction": map[string]any{"state": "UNKNOWN", "control": nil, "reason": "fixture absent"},
	}
}

func newFixedSeparationCaller(spheres ...map[string]any) *fixedSupercruiseSphereSeparationCaller {
	return &fixedSupercruiseSphereSeparationCaller{
		spheres: spheres, overheatAt: -1, chargeAt: -1, leaveCruiseAt: -1,
	}
}

func TestEliteFixedSupercruiseSphereSeparationExecutesOneFixedMechanicalSegment(t *testing.T) {
	caller := newFixedSeparationCaller(
		fixedSeparationDetectedSphere("PITCH_UP_YAW_RIGHT"),
		fixedSeparationDetectedSphere("PITCH_UP_YAW_RIGHT"),
	)
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteFixedSupercruiseSphereSeparationPackage(t), map[string]any{}, caller, reporter,
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`"completed":true`, `"directionConfirmations":2`, `"turnPulses":8`, `"fixedTurnDurationMs":6400`, `"separationDurationMs":30000`, `"separationSamples":60`, `"finalStatusConfirmations":2`, `"finalCommandedThrottle":0`} {
		if !contains(string(output), expected) {
			t.Fatalf("missing %s output=%s", expected, output)
		}
	}
	if caller.sphereIndex != 2 {
		t.Fatalf("sphere observations=%d want=2", caller.sphereIndex)
	}
	if caller.statusIndex != 64 {
		t.Fatalf("Status observations=%d want=64", caller.statusIndex)
	}
	if len(caller.controls) != 8 {
		t.Fatalf("controls=%v", caller.controls)
	}
	if len(caller.vectorOps) != 16 {
		t.Fatalf("vector operations=%v", caller.vectorOps)
	}
	for index := 0; index < len(caller.vectorOps); index += 2 {
		if caller.vectorOps[index] != "START:PITCH_UP_YAW_RIGHT" || caller.vectorOps[index+1] != "STOP:PITCH_UP_YAW_RIGHT" {
			t.Fatalf("vector operations=%v", caller.vectorOps)
		}
	}
	if got := caller.throttles; len(got) != 3 || got[0] != 0 || got[1] != 100 || got[2] != 0 {
		t.Fatalf("throttles=%v", got)
	}
	joined := joinEventPhases(reporter.payloads)
	for _, phase := range []string{"VERIFYING_SUPERCRUISE", "CONFIRMING_OUTWARD_DIRECTION", "EXECUTING_FIXED_OUTWARD_TURN", "SEPARATION_FLIGHT", "VERIFYING_FINAL_STATUS", "COMPLETED"} {
		if !contains(joined, `"phase":"`+phase+`"`) {
			t.Fatalf("missing phase %s events=%s", phase, joined)
		}
	}
	for _, evidence := range []string{`"captureTimestamp":"sphere-A"`, `"captureTimestamp":"sphere-B"`, `"sphereCenterX":1100`, `"sphereCenterY":500`, `"sphereRadiusPixels":500`, `"sphereConfidencePermille":850`} {
		if !contains(joined, evidence) {
			t.Fatalf("missing %s events=%s", evidence, joined)
		}
	}
}

func TestEliteFixedSupercruiseSphereSeparationFailsStoppedWhenDirectionIsAbsent(t *testing.T) {
	caller := newFixedSeparationCaller(
		fixedSeparationAbsentSphere(),
		fixedSeparationAbsentSphere(),
		fixedSeparationAbsentSphere(),
		fixedSeparationAbsentSphere(),
	)
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteFixedSupercruiseSphereSeparationPackage(t), map[string]any{}, caller, &fixtureReporter{},
	)
	if err == nil || !contains(err.Error(), "FIXED_SPHERE_SEPARATION_DIRECTION_UNKNOWN") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.controls) != 0 || containsInt(caller.throttles, 100) || caller.throttles[len(caller.throttles)-1] != 0 {
		t.Fatalf("controls=%v throttles=%v", caller.controls, caller.throttles)
	}
}

func TestEliteFixedSupercruiseSphereSeparationRejectsDirectionDisagreementBeforeInput(t *testing.T) {
	caller := newFixedSeparationCaller(
		fixedSeparationDetectedSphere("YAW_RIGHT"),
		fixedSeparationDetectedSphere("PITCH_UP"),
		fixedSeparationDetectedSphere("YAW_RIGHT"),
		fixedSeparationDetectedSphere("PITCH_UP"),
	)
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteFixedSupercruiseSphereSeparationPackage(t), map[string]any{}, caller, &fixtureReporter{},
	)
	if err == nil || !contains(err.Error(), "FIXED_SPHERE_SEPARATION_DIRECTION_NOT_STABLE") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.controls) != 0 || containsInt(caller.throttles, 100) || caller.throttles[len(caller.throttles)-1] != 0 {
		t.Fatalf("controls=%v throttles=%v", caller.controls, caller.throttles)
	}
}

func TestEliteFixedSupercruiseSphereSeparationUsesFirstConsecutiveCurrentPair(t *testing.T) {
	for _, tc := range []struct {
		name    string
		initial []map[string]any
	}{
		{
			name: "arrival direction changes before settling on the opposite yaw",
			initial: []map[string]any{
				fixedSeparationDetectedSphere("PITCH_UP_YAW_LEFT"),
				fixedSeparationDetectedSphere("YAW_LEFT"),
			},
		},
		{
			name: "a missing sphere breaks the direction streak",
			initial: []map[string]any{
				fixedSeparationDetectedSphere("YAW_RIGHT"),
				fixedSeparationAbsentSphere(),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := newFixedSeparationCaller(append(tc.initial,
				fixedSeparationDetectedSphere("YAW_RIGHT"),
				fixedSeparationDetectedSphere("YAW_RIGHT"),
			)...)
			_, err := (Runner{Sleep: immediateSleep}).Run(
				context.Background(), loadEliteFixedSupercruiseSphereSeparationPackage(t), map[string]any{}, caller, &fixtureReporter{},
			)
			if err != nil {
				t.Fatal(err)
			}
			if caller.sphereIndex != 4 || len(caller.controls) != 8 || len(caller.vectorOps) != 0 {
				t.Fatalf("sphere calls=%d controls=%v vector operations=%v", caller.sphereIndex, caller.controls, caller.vectorOps)
			}
			for _, control := range caller.controls {
				if control != "YAW_RIGHT" {
					t.Fatalf("controls=%v", caller.controls)
				}
			}
			if got := caller.throttles; len(got) != 3 || got[0] != 0 || got[1] != 100 || got[2] != 0 {
				t.Fatalf("throttles=%v", got)
			}
		})
	}
}

func TestEliteFixedSupercruiseSphereSeparationRechecksStatusBeforeTurning(t *testing.T) {
	caller := newFixedSeparationCaller(
		fixedSeparationDetectedSphere("YAW_RIGHT"),
		fixedSeparationDetectedSphere("YAW_RIGHT"),
	)
	caller.overheatAt = 1
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteFixedSupercruiseSphereSeparationPackage(t), map[string]any{}, caller, &fixtureReporter{},
	)
	if err == nil || !contains(err.Error(), "FIXED_SPHERE_SEPARATION_OVERHEATING:BEFORE_OUTWARD_TURN") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.controls) != 0 || containsInt(caller.throttles, 100) || caller.throttles[len(caller.throttles)-1] != 0 {
		t.Fatalf("controls=%v throttles=%v", caller.controls, caller.throttles)
	}
}

func TestEliteFixedSupercruiseSphereSeparationStopsOnUnsafeSeparationStatus(t *testing.T) {
	caller := newFixedSeparationCaller(
		fixedSeparationDetectedSphere("YAW_RIGHT"),
		fixedSeparationDetectedSphere("YAW_RIGHT"),
	)
	caller.overheatAt = 3
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteFixedSupercruiseSphereSeparationPackage(t), map[string]any{}, caller, &fixtureReporter{},
	)
	if err == nil || !contains(err.Error(), "FIXED_SPHERE_SEPARATION_OVERHEATING:SEPARATION_FLIGHT") {
		t.Fatalf("error=%v", err)
	}
	if !containsInt(caller.throttles, 100) || caller.throttles[len(caller.throttles)-1] != 0 {
		t.Fatalf("throttles=%v", caller.throttles)
	}
}

func stellarLimb(center int, coverage int, edge bool) map[string]any {
	return map[string]any{
		"state": "VISIBLE", "centerColumn": center, "coveragePermille": coverage,
		"leftEdge": edge && center < 128, "rightEdge": edge && center >= 128,
	}
}

func stellarLowSignal() map[string]any {
	return map[string]any{
		"state": "LOW_SIGNAL", "centerColumn": nil, "coveragePermille": 0,
		"leftEdge": false, "rightEdge": false,
	}
}

func runStellarArrival(t *testing.T, caller *fixedSupercruiseSphereSeparationCaller, reporter *fixtureReporter) (json.RawMessage, error) {
	t.Helper()
	return (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteFixedSupercruiseSphereSeparationPackage(t),
		map[string]any{"mode": "STELLAR_ARRIVAL"}, caller, reporter,
	)
}

func stellarArrivalBeyondFixedTurn() []map[string]any {
	limbs := []map[string]any{stellarLimb(147, 400, false), stellarLimb(149, 399, false)}
	// At the nominal eighth pulse, the star is on the edge and still visible.
	for pulse := range 7 {
		limbs = append(limbs, stellarLimb(150+10*pulse, 390-30*pulse, pulse >= 5))
	}
	return append(limbs, stellarLimb(231, 95, true), stellarLowSignal(), stellarLowSignal(), stellarLowSignal(), stellarLowSignal())
}

func TestEliteStellarArrivalTracksPastFixedAngleBeforeAccelerating(t *testing.T) {
	caller := newFixedSeparationCaller()
	caller.overheatAt = 0
	caller.limbs = stellarArrivalBeyondFixedTurn()
	for range 8 {
		caller.limbs = append(caller.limbs, stellarLowSignal())
	}
	reporter := &fixtureReporter{}
	output, err := runStellarArrival(t, caller, reporter)
	if err != nil {
		t.Fatal(err)
	}
	if caller.sphereIndex != 0 || caller.pulsesAtFull != 11 || len(caller.throttles) != 3 || caller.throttles[2] != 0 {
		t.Fatalf("circle calls=%d pulses when accelerating=%d throttles=%v", caller.sphereIndex, caller.pulsesAtFull, caller.throttles)
	}
	for _, control := range caller.controls {
		if control != "YAW_LEFT" {
			t.Fatalf("changed the observed outward direction: %v", caller.controls)
		}
	}
	if !contains(string(output), `"turnPulses":11`) || !contains(string(output), `"marginPulses":2`) {
		t.Fatalf("missing measured turn details: %s", output)
	}
	events := joinEventPhases(reporter.payloads)
	for _, want := range []string{"STELLAR_LIMB_REACHED_OUTWARD_EDGE", "VERIFYING_STELLAR_HEADING", "VERIFYING_STELLAR_SEPARATION"} {
		if !contains(events, want) {
			t.Fatalf("missing %s", want)
		}
	}
}

func TestEliteStellarArrivalLeavesThrottleZeroWhenNoEdgeWasWitnessed(t *testing.T) {
	caller := newFixedSeparationCaller()
	caller.limbs = []map[string]any{
		stellarLimb(148, 400, false), stellarLimb(149, 390, false),
		stellarLimb(160, 360, false), stellarLowSignal(), stellarLowSignal(),
	}
	_, err := runStellarArrival(t, caller, &fixtureReporter{})
	if err == nil || !contains(err.Error(), "STELLAR_ARRIVAL_LIMB_LOST_BEFORE_EDGE_CONFIRMED") {
		t.Fatalf("error=%v", err)
	}
	if containsInt(caller.throttles, 100) || caller.throttles[len(caller.throttles)-1] != 0 {
		t.Fatalf("throttles=%v", caller.throttles)
	}
}

func TestEliteStellarArrivalRechecksWeakOppositeSignalAfterEdgeExit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		confirm map[string]any
		clears  bool
	}{
		{name: "isolated signal", confirm: stellarLowSignal(), clears: true},
		{name: "persistent signal", confirm: stellarLimb(50, 11, false)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := newFixedSeparationCaller()
			caller.limbs = stellarArrivalBeyondFixedTurn()
			caller.limbs[len(caller.limbs)-1] = stellarLimb(51, 10, false)
			caller.limbs = append(caller.limbs, tc.confirm)
			for range 8 {
				caller.limbs = append(caller.limbs, stellarLowSignal())
			}
			reporter := &fixtureReporter{}
			output, err := runStellarArrival(t, caller, reporter)
			if tc.clears {
				if err != nil || caller.pulsesAtFull != 11 || !contains(string(output), `"edgeCoveragePermille":95`) {
					t.Fatalf("output=%s error=%v pulses at full=%d", output, err, caller.pulsesAtFull)
				}
			} else if err == nil || !contains(err.Error(), "STELLAR_ARRIVAL_OPPOSITE_SIGNAL_UNRESOLVED") || containsInt(caller.throttles, 100) {
				t.Fatalf("error=%v throttles=%v", err, caller.throttles)
			}
			if !contains(joinEventPhases(reporter.payloads), "RECHECKING_WEAK_OPPOSITE_STELLAR_SIGNAL") {
				t.Fatal("opposite-side signal decision missing")
			}
		})
	}
}

func TestEliteStellarArrivalBrakesOnReappearanceDuringSeparation(t *testing.T) {
	caller := newFixedSeparationCaller()
	caller.limbs = append(stellarArrivalBeyondFixedTurn(), stellarLowSignal(), stellarLimb(179, 210, true))
	_, err := runStellarArrival(t, caller, &fixtureReporter{})
	if err == nil || !contains(err.Error(), "STELLAR_ARRIVAL_LIMB_REAPPEARED:VERIFYING_STELLAR_SEPARATION") {
		t.Fatalf("error=%v", err)
	}
	if caller.pulsesAtFull != 11 || caller.throttles[len(caller.throttles)-1] != 0 {
		t.Fatalf("pulses when accelerating=%d throttles=%v", caller.pulsesAtFull, caller.throttles)
	}
}

func TestEliteStellarArrivalSeparationUsesClockDeadlines(t *testing.T) {
	caller := newFixedSeparationCaller()
	caller.limbs = stellarArrivalBeyondFixedTurn()
	for range 8 {
		caller.limbs = append(caller.limbs, stellarLowSignal())
	}
	now := time.Unix(1, 0)
	var full, stopped time.Time
	var statusOffsets []time.Duration
	caller.onCall = func(id string, inputs map[string]any) {
		switch id {
		case "elite-dangerous/set-throttle":
			if inputs["percent"] == int64(100) {
				full = now
			} else if !full.IsZero() {
				stopped = now
			}
		case "elite-dangerous/filesystem/status":
			if !full.IsZero() && stopped.IsZero() {
				statusOffsets = append(statusOffsets, now.Sub(full))
			}
			now = now.Add(160 * time.Millisecond)
		case "elite-dangerous/supercruise-sphere-direction":
			now = now.Add(90 * time.Millisecond)
		}
	}
	runner := Runner{
		Now: func() time.Time { return now },
		Sleep: func(_ context.Context, duration time.Duration) error {
			now = now.Add(duration)
			return nil
		},
	}
	_, err := runner.Run(context.Background(), loadEliteFixedSupercruiseSphereSeparationPackage(t),
		map[string]any{"mode": "STELLAR_ARRIVAL"}, caller, &fixtureReporter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(statusOffsets) != 60 || stopped.Sub(full) != 30250*time.Millisecond {
		t.Fatalf("separation=%s Status samples=%d", stopped.Sub(full), len(statusOffsets))
	}
	for index, offset := range statusOffsets {
		if want := time.Duration(index+1) * 500 * time.Millisecond; offset != want {
			t.Fatalf("sample %d taken at %s, want %s", index+1, offset, want)
		}
	}
}

func containsInt(values []int, wanted int) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
