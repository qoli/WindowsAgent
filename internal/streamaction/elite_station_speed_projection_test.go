package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
)

const missingStationDistance = -1

type stationProjectionFixture struct {
	t              *testing.T
	now            time.Time
	distances      []int
	readCount      int
	distanceFailAt int
	statusFailAt   int
	statusCount    int
	staleCaptureAt int
	lastCapture    string
	readLatencies  map[int]time.Duration
	speeds         []string
	throttles      []int64
	recoverCompass bool
	alignmentRead  int
	stoppedSamples int
	afterAlignment []int
}

func (f *stationProjectionFixture) Call(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	switch id {
	case "elite-dangerous/request-docking-range":
		if inputs["targetName"] != "Station A" {
			f.t.Fatalf("unexpected range inputs: %v", inputs)
		}
		capturedAt := f.now.Format(time.RFC3339Nano)
		f.readCount++
		if f.readCount == f.staleCaptureAt {
			capturedAt = f.lastCapture
		}
		f.lastCapture = capturedAt
		f.now = f.now.Add(400*time.Millisecond + f.readLatencies[f.readCount])
		if f.readCount == f.distanceFailAt {
			return nil, &scriptlaunch.Error{Code: "JOB_DEADLINE_EXCEEDED", Stage: "executing-script", Cause: context.DeadlineExceeded}
		}
		reading := missingStationDistance
		if f.readCount <= len(f.distances) {
			reading = f.distances[f.readCount-1]
		}
		if index := f.readCount - f.alignmentRead - 1; f.alignmentRead > 0 && index < len(f.afterAlignment) {
			reading = f.afterAlignment[index]
		}
		state := "DENIED"
		var distance any = reading
		reason := "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"
		if reading == missingStationDistance {
			state = "UNKNOWN"
			distance = nil
			reason = "DISTANCE_TEXT_INVALID"
		} else if reading < 7500 {
			state = "ALLOWED"
			reason = "DISPLAY_DISTANCE_BELOW_THRESHOLD"
		}
		return json.Marshal(map[string]any{
			"profile": map[string]any{"capturedAt": capturedAt},
			"requestDockingRange": map[string]any{
				"state": state, "distanceMeters": distance, "unit": "KM",
				"evidence": map[string]any{"reason": reason, "matchedTargetName": "STATION A"},
			},
		})
	case "elite-dangerous/filesystem/status":
		f.statusCount++
		flags := 0
		if f.statusCount == f.statusFailAt {
			flags = 16
		}
		return json.Marshal(map[string]any{
			"state": "AVAILABLE", "freshness": "STALE",
			"data":   map[string]any{"Flags": flags, "Flags2": 0, "GuiFocus": 0},
			"source": map[string]any{"sourceTimestamp": "2025-12-31T23:59:00Z"},
		})
	case "elite-dangerous/set-throttle":
		percent := inputs["percent"].(int64)
		f.throttles = append(f.throttles, percent)
		return json.Marshal(map[string]any{"control": map[int64]string{0: "SetSpeedZero", 75: "SetSpeed75"}[percent]})
	case "elite-dangerous/ship-speed":
		if len(f.throttles) == 0 || f.throttles[len(f.throttles)-1] != 0 {
			f.t.Fatal("verified stopped before zero throttle")
		}
		state := "STOPPED"
		if len(f.speeds) > 0 {
			state = f.speeds[0]
			f.speeds = f.speeds[1:]
		}
		if state == "STOPPED" {
			f.stoppedSamples++
		} else if state == "MOVING" || state == "LOW_SPEED" {
			f.stoppedSamples = 0
		}
		capturedAt := f.now.Format(time.RFC3339Nano)
		f.now = f.now.Add(250 * time.Millisecond)
		return json.Marshal(map[string]any{
			"profile": map[string]any{"capturedAt": capturedAt},
			"speed":   map[string]any{"state": state},
		})
	case "elite-dangerous/align-station-target":
		if !f.recoverCompass || f.alignmentRead != 0 || f.stoppedSamples < 3 || !reflect.DeepEqual(f.throttles, []int64{75, 0}) {
			f.t.Fatalf("unexpected correction before stopped confirmation: inputs=%v throttle=%v speed confirmations=%d", inputs, f.throttles, f.stoppedSamples)
		}
		if inputs["alignmentPurpose"] != "DOCKING_APPROACH" || inputs["dockingAimOffsetX"] != int64(-6) || inputs["stopBeforeAlign"] != false || inputs["targetName"] != "Station A" {
			f.t.Fatalf("unexpected correction inputs: %v", inputs)
		}
		f.alignmentRead = f.readCount
		f.now = f.now.Add(2 * time.Second)
		return json.RawMessage(`{"completed":true,"finalPhase":"COMPLETED","stableConfirmations":3}`), nil
	default:
		return nil, errors.New("unexpected named approach child: " + id)
	}
}

func (f *stationProjectionFixture) run(t *testing.T, duration int, cancelOnProjection bool) (json.RawMessage, *fixtureReporter, error) {
	t.Helper()
	f.t = t
	f.now = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reporter := &fixtureReporter{}
	runner := Runner{
		Now: func() time.Time { return f.now },
		Sleep: func(ctx context.Context, duration time.Duration) error {
			if cancelOnProjection && len(reporter.payloads) > 0 && contains(string(reporter.payloads[len(reporter.payloads)-1]), `"stationDistanceTrend":"PROJECTED"`) {
				cancel()
				return ctx.Err()
			}
			f.now = f.now.Add(duration)
			return nil
		},
	}
	inputs := map[string]any{"targetName": "Station A", "throttlePercent": float64(75), "stopAtStationDistanceMeters": float64(7000), "maxDurationMs": float64(duration)}
	if f.recoverCompass {
		inputs["allowStoppedCompassRecovery"] = true
	}
	output, err := runner.Run(ctx, loadEliteAdvanceTowardStationPackage(t), inputs, f, reporter)
	return output, reporter, err
}

func TestEliteNamedApproachRestoresCompassViewAfterStoppedOCRLoss(t *testing.T) {
	f := stationProjectionFixture{
		distances:      []int{9100, 9100, 9000, 8800},
		recoverCompass: true,
		speeds:         []string{"MOVING", "STOPPED", "UNKNOWN", "STOPPED", "STOPPED"},
		afterAlignment: []int{8300, 8300, 8290, 8090, 7790, 7400, 6990, 6910, 6910, 6910},
	}
	output, reporter, err := f.run(t, 120000, false)
	if err != nil || f.alignmentRead == 0 || !reflect.DeepEqual(f.throttles, []int64{75, 0, 75, 0}) || !contains(string(output), `"finalStationDistanceMeters":6910`) {
		t.Fatalf("output=%s throttle=%v alignment read=%d err=%v", output, f.throttles, f.alignmentRead, err)
	}
	var corrected, resumed bool
	for _, raw := range reporter.payloads {
		if contains(string(raw), "NAMED_RANGE_LOST_AND_SHIP_STOPPED") {
			corrected = contains(string(raw), `"stoppedConfirmations":3`)
		}
		if contains(string(raw), "FORWARD_THROTTLE_RESUMED_AFTER_MEASURED_DISTANCE") {
			resumed = corrected && contains(string(raw), `"distanceConfirmations":2`) && contains(string(raw), `"acceptedStationDistanceMeters":8300`)
		}
	}
	if !resumed {
		t.Fatalf("Compass recovery did not use newly measured distance: %s", joinEventPhases(reporter.payloads))
	}
}

func TestEliteNamedApproachBaselineAllowsIntermittentOCR(t *testing.T) {
	f := stationProjectionFixture{
		distances: []int{
			9400, missingStationDistance, missingStationDistance, missingStationDistance, missingStationDistance,
			9350, 9300, 9140, 9000, 8650, 8300, 7950, 7600, 7250, 6980, 6910, 6910, 6910,
		},
	}
	output, reporter, err := f.run(t, 30000, false)
	if err != nil || !reflect.DeepEqual(f.throttles, []int64{75, 0}) || !contains(string(output), `"initialStationDistanceMeters":9350`) {
		t.Fatalf("output=%s throttle=%v err=%v", output, f.throttles, err)
	}
	var appliedAfterSecondReading bool
	for _, raw := range reporter.payloads {
		if contains(string(raw), "FORWARD_THROTTLE_APPLIED") {
			appliedAfterSecondReading = contains(string(raw), `"sample":6`)
			break
		}
	}
	if !appliedAfterSecondReading {
		t.Fatalf("throttle was not gated on the second live reading: %s", joinEventPhases(reporter.payloads))
	}
}

func TestEliteNamedApproachBaselineExpiresAcrossLongOCRGap(t *testing.T) {
	f := stationProjectionFixture{
		distances:     []int{9400, missingStationDistance, missingStationDistance, missingStationDistance, missingStationDistance, 9350},
		readLatencies: map[int]time.Duration{6: 3 * time.Second},
	}
	_, _, err := f.run(t, 30000, false)
	if err == nil || !contains(err.Error(), "did not produce a stable baseline") || len(f.throttles) != 0 {
		t.Fatalf("throttle=%v err=%v", f.throttles, err)
	}
}

func TestEliteStationSpeedProjectionCarriesMissingAndImplausibleFrames(t *testing.T) {
	f := stationProjectionFixture{
		distances: []int{9400, 9350, 9300, 9140, missingStationDistance, 0, 9000, 8650, 8300, 7950, 7600, 7250, 6980, 6960, 6960, missingStationDistance, 6950, 6950},
		speeds:    []string{"LOW_SPEED", "STOPPED", "UNKNOWN", "STOPPED", "STOPPED"},
	}
	output, reporter, err := f.run(t, 30000, false)
	if err != nil || !reflect.DeepEqual(f.throttles, []int64{75, 0}) || !contains(string(output), `"projectedSampleCount":2`) || !contains(string(output), `"finalStationDistanceMeters":6950`) {
		t.Fatalf("output=%s throttle=%v err=%v", output, f.throttles, err)
	}
	projected := 0
	for _, payload := range reporter.payloads {
		var event struct {
			Reason     string `json:"reason"`
			Trend      string `json:"stationDistanceTrend"`
			Accepted   int    `json:"acceptedStationDistanceMeters"`
			Projection struct {
				Allowed   bool    `json:"allowed"`
				Age       int     `json:"ageMs"`
				Anchor    int     `json:"anchorDistanceMeters"`
				Estimated float64 `json:"estimatedDistanceMeters"`
				Lower     float64 `json:"lowerDistanceAfterLookaheadMeters"`
				Freshness string  `json:"statusFreshness"`
			} `json:"distanceProjection"`
		}
		if err := json.Unmarshal(payload, &event); err != nil {
			t.Fatal(err)
		}
		if event.Trend == "PROJECTED" {
			projected++
			if !event.Projection.Allowed || event.Projection.Anchor != 9140 || event.Accepted != 9140 || event.Projection.Estimated >= 9140 || event.Projection.Lower <= 7000 || event.Projection.Age <= 0 || event.Projection.Freshness != "STALE" {
				t.Fatalf("invalid projection or evidence anchor: %s", payload)
			}
			if projected == 2 && event.Reason != "STATION_DISTANCE_DISCONTINUITY" {
				t.Fatalf("did not reject range outlier: %s", payload)
			}
		}
	}
	if projected != 2 {
		t.Fatalf("projected samples=%d", projected)
	}
}

func TestEliteStationSpeedProjectionBrakesAndResumesFromVerifiedRange(t *testing.T) {
	f := stationProjectionFixture{
		distances: []int{7950, 7900, 7750, missingStationDistance, 7650, 7650, 7650, 7350, 7100, 6980, 6920, 6920, 6920},
	}
	output, reporter, err := f.run(t, 30000, false)
	if err != nil || !reflect.DeepEqual(f.throttles, []int64{75, 0, 75, 0}) || !contains(string(output), `"brakedReacquisitionCount":1`) || !contains(string(output), `"finalStationDistanceMeters":6920`) {
		t.Fatalf("output=%s throttle=%v err=%v", output, f.throttles, err)
	}
	var braking, resumed bool
	for _, raw := range reporter.payloads {
		if contains(string(raw), `"reason":"STOP_DISTANCE_WITHIN_PROJECTION_MARGIN"`) && contains(string(raw), `"commandedThrottle":0`) {
			braking = true
		}
		if contains(string(raw), `"reason":"FORWARD_THROTTLE_RESUMED_AFTER_MEASURED_DISTANCE"`) && contains(string(raw), `"stoppedConfirmations":0`) && contains(string(raw), `"distanceConfirmations":2`) {
			resumed = true
		}
	}
	if !braking || !resumed {
		t.Fatalf("brake=%v resume=%v", braking, resumed)
	}
}

func TestEliteStationSpeedProjectionLetsCoastingReachTheMeasuredGoal(t *testing.T) {
	f := stationProjectionFixture{
		distances: []int{7800, 7750, 7600, 7300, 7180, missingStationDistance, 7110, 7050, 6990, 6940, 6930, 6930},
		speeds:    []string{"MOVING", "STOPPED", "STOPPED", "STOPPED"},
	}
	output, _, err := f.run(t, 30000, false)
	if err != nil || !reflect.DeepEqual(f.throttles, []int64{75, 0}) || len(f.speeds) != 0 || !contains(string(output), `"brakedReacquisitionCount":0`) || !contains(string(output), `"finalStationDistanceMeters":6930`) {
		t.Fatalf("output=%s throttle=%v speed observations remaining=%d err=%v", output, f.throttles, len(f.speeds), err)
	}
}

func TestEliteStationSpeedProjectionStopsOnExpiredEvidenceOrInfrastructureFailure(t *testing.T) {
	for _, test := range []struct {
		name            string
		distances       []int
		latencies       map[int]time.Duration
		failureAt       int
		invalidStatusAt int
		cancel          bool
		wantError       string
		wantEvidence    string
	}{
		{"expired", []int{9400, 9350, 9300}, map[int]time.Duration{4: 3 * time.Second}, 0, 0, false, "timed out at zero throttle", "ANCHOR_EXPIRED"},
		{"runtime failure", []int{9400, 9350, 9300}, nil, 4, 0, false, "observation failed while advancing", "JOB_DEADLINE_EXCEEDED"},
		{"flight mode changed", []int{9400, 9350, 9300}, nil, 0, 2, false, "requires normal space", "FORWARD_THROTTLE_APPLIED"},
		{"cancelled", []int{9400, 9350, 9300}, nil, 0, 0, true, "context canceled", "HEADROOM_AVAILABLE"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := stationProjectionFixture{distances: test.distances, readLatencies: test.latencies, distanceFailAt: test.failureAt, statusFailAt: test.invalidStatusAt}
			output, reporter, err := f.run(t, 5000, test.cancel)
			if err == nil || !contains(err.Error(), test.wantError) || output != nil || !reflect.DeepEqual(f.throttles, []int64{75, 0}) {
				t.Fatalf("output=%s throttle=%v err=%v", output, f.throttles, err)
			}
			seen := false
			for _, raw := range reporter.payloads {
				seen = seen || contains(string(raw), test.wantEvidence)
			}
			if !seen {
				t.Fatalf("missing evidence %q", test.wantEvidence)
			}
		})
	}
}

func TestEliteStationSpeedProjectionCannotRenewFromRepeatedCapture(t *testing.T) {
	f := stationProjectionFixture{distances: []int{9400, 9350, 9300, 9100}, staleCaptureAt: 4}
	output, reporter, err := f.run(t, 5000, false)
	if err == nil || output != nil || !reflect.DeepEqual(f.throttles, []int64{75, 0}) {
		t.Fatalf("output=%s throttle=%v err=%v", output, f.throttles, err)
	}
	seen := false
	for _, raw := range reporter.payloads {
		if contains(string(raw), "NAMED_DISTANCE_EVIDENCE_NOT_CURRENT") && contains(string(raw), `"anchorDistanceMeters":9300`) {
			seen = true
		}
		if contains(string(raw), `"acceptedStationDistanceMeters":9100`) {
			t.Fatalf("repeated capture renewed the anchor: %s", raw)
		}
	}
	if !seen {
		t.Fatal("missing repeated-capture projection evidence")
	}
}
