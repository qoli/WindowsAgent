package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
)

type advanceTowardStationCaller struct {
	observations  []json.RawMessage
	index         int
	throttles     []int
	distanceError error
	distanceCalls int
	now           time.Time
	statusReads   int
	targetChange  bool
}

func (c *advanceTowardStationCaller) Call(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	switch id {
	case "elite-dangerous/request-docking-range":
		c.distanceCalls++
		if c.distanceError != nil {
			return nil, c.distanceError
		}
		if c.index >= len(c.observations) {
			return nil, errors.New("unexpected Station distance observation")
		}
		result := c.observations[c.index]
		c.index++
		var decoded map[string]any
		if err := json.Unmarshal(result, &decoded); err != nil {
			return nil, err
		}
		if decoded["profile"] == nil {
			decoded["profile"] = map[string]any{"capturedAt": c.now.Format(time.RFC3339Nano)}
		}
		c.now = c.now.Add(600 * time.Millisecond)
		return json.Marshal(decoded)
	case "elite-dangerous/filesystem/status":
		c.statusReads++
		target := "STATION A"
		if c.targetChange && c.statusReads > 1 {
			target = "STATION B"
		}
		return json.Marshal(map[string]any{
			"state": "AVAILABLE", "freshness": "CURRENT",
			"source": map[string]any{"sourceTimestamp": c.now.Format(time.RFC3339Nano)},
			"data": map[string]any{"Flags": 0, "Flags2": 0, "Destination": map[string]any{
				"Name": target, "System": 123,
			}},
		})
	case "elite-dangerous/ship-speed":
		if len(c.throttles) == 0 || c.throttles[len(c.throttles)-1] != 0 {
			return nil, errors.New("STOPPED observation requested before zero throttle")
		}
		return json.Marshal(map[string]any{"speed": map[string]any{"state": "STOPPED"}, "profile": map[string]any{"capturedAt": c.now.Format(time.RFC3339Nano)}})
	case "elite-dangerous/set-throttle":
		percent, ok := inputs["percent"].(int64)
		if !ok {
			return nil, errors.New("throttle percent is not an integer")
		}
		c.throttles = append(c.throttles, int(percent))
		control := map[int64]string{0: "SetSpeedZero", 75: "SetSpeed75", 100: "SetSpeed100"}[percent]
		return json.Marshal(map[string]any{"schemaVersion": 1, "selection": percent, "control": control})
	default:
		return nil, errors.New("unexpected advance-toward-station child Action: " + id)
	}
}

func stationDistanceObservation(state string, distance any, reason string) json.RawMessage {
	value, _ := json.Marshal(map[string]any{
		"requestDockingRange": map[string]any{
			"state": state, "distanceMeters": distance, "unit": "KM",
			"evidence": map[string]any{"reason": reason},
		},
	})
	return value
}

func loadEliteAdvanceTowardStationPackage(t *testing.T) *Package {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "advance-toward-station"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func advanceTowardStationInputs() map[string]any {
	return map[string]any{
		"throttlePercent":             float64(75),
		"stopAtStationDistanceMeters": float64(7500 - 1),
		"maxDurationMs":               float64(10000),
	}
}

func runEliteLowerLeftApproach(t *testing.T, caller *advanceTowardStationCaller, inputs map[string]any, reporter *fixtureReporter) (json.RawMessage, error) {
	t.Helper()
	caller.now = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	runner := Runner{
		Now: func() time.Time { return caller.now },
		Sleep: func(_ context.Context, duration time.Duration) error {
			caller.now = caller.now.Add(duration)
			return nil
		},
	}
	return runner.Run(context.Background(), loadEliteAdvanceTowardStationPackage(t), inputs, caller, reporter)
}

func TestEliteAdvanceTowardStationStopsBeforeConfirmingTargetDistance(t *testing.T) {
	caller := &advanceTowardStationCaller{observations: []json.RawMessage{
		stationDistanceObservation("DENIED", 9000, "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"),
		stationDistanceObservation("DENIED", 8900, "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"),
		stationDistanceObservation("DENIED", 8200, "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"),
		stationDistanceObservation("ALLOWED", 7400, "DISPLAY_DISTANCE_BELOW_THRESHOLD"),
		stationDistanceObservation("ALLOWED", 7390, "DISPLAY_DISTANCE_BELOW_THRESHOLD"),
		stationDistanceObservation("ALLOWED", 7370, "DISPLAY_DISTANCE_BELOW_THRESHOLD"),
		stationDistanceObservation("ALLOWED", 7350, "DISPLAY_DISTANCE_BELOW_THRESHOLD"),
	}}
	reporter := &fixtureReporter{}
	output, err := runEliteLowerLeftApproach(t, caller, advanceTowardStationInputs(), reporter)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(string(output), `"finalPhase":"STATION_DISTANCE_REACHED"`) ||
		!contains(string(output), `"initialStationDistanceMeters":8900`) ||
		!contains(string(output), `"finalStationDistanceMeters":7350`) {
		t.Fatalf("output=%s", output)
	}
	if len(caller.throttles) != 2 || caller.throttles[0] != 75 || caller.throttles[1] != 0 {
		t.Fatalf("throttles=%v", caller.throttles)
	}
	targetStopSeen := false
	for _, payload := range reporter.payloads {
		if contains(string(payload), `"reason":"TARGET_DISTANCE_CANDIDATE_STOPPED"`) &&
			contains(string(payload), `"commandedThrottle":0`) {
			targetStopSeen = true
		}
	}
	if !targetStopSeen {
		t.Fatalf("payloads=%v", reporter.payloads)
	}
}

func TestEliteAdvanceTowardStationDoesNotMoveWhenTargetAlreadyReached(t *testing.T) {
	caller := &advanceTowardStationCaller{observations: []json.RawMessage{
		stationDistanceObservation("ALLOWED", 7100, "DISPLAY_DISTANCE_BELOW_THRESHOLD"),
		stationDistanceObservation("ALLOWED", 7000, "DISPLAY_DISTANCE_BELOW_THRESHOLD"),
	}}
	output, err := runEliteLowerLeftApproach(t, caller, advanceTowardStationInputs(), &fixtureReporter{})
	if err != nil {
		t.Fatal(err)
	}
	if !contains(string(output), `"finalPhase":"TARGET_ALREADY_REACHED"`) {
		t.Fatalf("output=%s", output)
	}
	if len(caller.throttles) != 1 || caller.throttles[0] != 0 {
		t.Fatalf("throttles=%v", caller.throttles)
	}
}

func TestEliteAdvanceTowardStationStopsWhenTrustedDistanceMovesAway(t *testing.T) {
	caller := &advanceTowardStationCaller{observations: []json.RawMessage{
		stationDistanceObservation("DENIED", 9000, "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"),
		stationDistanceObservation("DENIED", 8950, "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"),
		stationDistanceObservation("DENIED", 9000, "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"),
		stationDistanceObservation("DENIED", 9100, "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"),
	}}
	_, err := runEliteLowerLeftApproach(t, caller, advanceTowardStationInputs(), &fixtureReporter{})
	if err == nil || !strings.Contains(err.Error(), "increased for two consecutive trusted samples") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.throttles) != 2 || caller.throttles[0] != 75 || caller.throttles[1] != 0 {
		t.Fatalf("throttles=%v", caller.throttles)
	}
}

func TestEliteAdvanceTowardStationNeverMovesWithoutStableDistanceBaseline(t *testing.T) {
	caller := &advanceTowardStationCaller{observations: []json.RawMessage{
		stationDistanceObservation("UNKNOWN", nil, "DISTANCE_TEXT_INVALID"),
		stationDistanceObservation("UNKNOWN", nil, "DISTANCE_REGIONS_MISSING"),
		stationDistanceObservation("UNKNOWN", nil, "DISTANCE_TEXT_INVALID"),
		stationDistanceObservation("UNKNOWN", nil, "DISTANCE_REGIONS_MISSING"),
		stationDistanceObservation("UNKNOWN", nil, "DISTANCE_TEXT_INVALID"),
	}}
	_, err := runEliteLowerLeftApproach(t, caller, advanceTowardStationInputs(), &fixtureReporter{})
	if err == nil || !strings.Contains(err.Error(), "no throttle was applied") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.throttles) != 0 {
		t.Fatalf("throttles=%v", caller.throttles)
	}
}

func TestEliteAdvanceTowardStationCarriesScaleDropWithoutAcceptingItsDistance(t *testing.T) {
	caller := &advanceTowardStationCaller{observations: []json.RawMessage{
		stationDistanceObservation("DENIED", 10000, "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"),
		stationDistanceObservation("DENIED", 10000, "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"),
		stationDistanceObservation("DENIED", 9990, "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"),
		json.RawMessage(`{"profile":{"capturedAt":"2026-01-01T00:00:04Z"},"requestDockingRange":{"state":"ALLOWED","distanceMeters":9.981,"displayText":"9.981M","unit":"M","evidence":{"reason":"DISPLAY_DISTANCE_BELOW_THRESHOLD","rawTexts":["9.981m"],"detectionConfidence":0.98,"recognitionConfidence":0.95}}}`),
		stationDistanceObservation("UNKNOWN", nil, "DISTANCE_TEXT_INVALID"),
		stationDistanceObservation("DENIED", 9700, "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"),
		stationDistanceObservation("DENIED", 9200, "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"),
		stationDistanceObservation("DENIED", 8700, "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"),
		stationDistanceObservation("DENIED", 8100, "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"),
		stationDistanceObservation("ALLOWED", 7420, "DISPLAY_DISTANCE_BELOW_THRESHOLD"),
		stationDistanceObservation("ALLOWED", 7400, "DISPLAY_DISTANCE_BELOW_THRESHOLD"),
		stationDistanceObservation("ALLOWED", 7380, "DISPLAY_DISTANCE_BELOW_THRESHOLD"),
		stationDistanceObservation("ALLOWED", 7360, "DISPLAY_DISTANCE_BELOW_THRESHOLD"),
	}}
	reporter := &fixtureReporter{}
	inputs := advanceTowardStationInputs()
	inputs["maxDurationMs"] = float64(30000)
	output, err := runEliteLowerLeftApproach(t, caller, inputs, reporter)
	if err != nil || !contains(string(output), `"projectedSampleCount":2`) || !contains(string(output), `"finalStationDistanceMeters":7360`) {
		t.Fatalf("output=%s error=%v", output, err)
	}
	if len(caller.throttles) != 2 || caller.throttles[0] != 75 || caller.throttles[1] != 0 {
		t.Fatalf("observations=%d throttles=%v", caller.index, caller.throttles)
	}
	outlierSeen := false
	for _, raw := range reporter.payloads {
		var event struct {
			Reason           string  `json:"reason"`
			Accepted         float64 `json:"acceptedStationDistanceMeters"`
			Observed         float64 `json:"observedStationDistanceMeters"`
			DistanceEvidence struct {
				DisplayText           string   `json:"displayText"`
				Unit                  string   `json:"unit"`
				CapturedAt            string   `json:"capturedAt"`
				RawTexts              []string `json:"rawTexts"`
				RecognitionConfidence float64  `json:"recognitionConfidence"`
			} `json:"distanceEvidence"`
		}
		if err := json.Unmarshal(raw, &event); err != nil {
			t.Fatal(err)
		}
		if event.Reason == "TARGET_DISTANCE_CANDIDATE_STOPPED" && event.Observed == 9.981 {
			t.Fatalf("scale drop was accepted as a target candidate: %s", raw)
		}
		if event.Reason == "STATION_DISTANCE_DISCONTINUITY" {
			outlierSeen = true
			if event.Accepted != 9990 || event.DistanceEvidence.DisplayText != "9.981M" || event.DistanceEvidence.Unit != "M" || event.DistanceEvidence.CapturedAt != "2026-01-01T00:00:04Z" || len(event.DistanceEvidence.RawTexts) != 1 || event.DistanceEvidence.RawTexts[0] != "9.981m" || event.DistanceEvidence.RecognitionConfidence != 0.95 {
				t.Fatalf("missing current OCR evidence: %s", raw)
			}
		}
	}
	if !outlierSeen {
		t.Fatal("missing scale discontinuity evidence")
	}
}

func TestEliteAdvanceTowardStationBrakesWhenLowerLeftTargetLockChanges(t *testing.T) {
	caller := &advanceTowardStationCaller{targetChange: true, observations: []json.RawMessage{
		stationDistanceObservation("DENIED", 10000, "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"),
		stationDistanceObservation("DENIED", 9990, "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"),
		stationDistanceObservation("UNKNOWN", nil, "DISTANCE_TEXT_INVALID"),
	}}
	_, err := runEliteLowerLeftApproach(t, caller, advanceTowardStationInputs(), &fixtureReporter{})
	if err == nil || !contains(err.Error(), "lost its verified target lock") || len(caller.throttles) != 2 || caller.throttles[0] != 75 || caller.throttles[1] != 0 {
		t.Fatalf("throttles=%v error=%v", caller.throttles, err)
	}
}

func TestEliteAdvanceTowardStationDoesNotRetryInfrastructureFailureForBaseline(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode string
	}{
		{"uncoded", errors.New("OCR worker unavailable"), `"errorCode":null`},
		{"deadline", &scriptlaunch.Error{Code: "JOB_DEADLINE_EXCEEDED", Stage: "executing-script", Cause: context.DeadlineExceeded}, `"errorCode":"JOB_DEADLINE_EXCEEDED"`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			caller := &advanceTowardStationCaller{distanceError: test.err}
			reporter := &fixtureReporter{}
			_, err := runEliteLowerLeftApproach(t, caller, advanceTowardStationInputs(), reporter)
			if err == nil || !strings.Contains(err.Error(), "observation failed before throttle") {
				t.Fatalf("error=%v", err)
			}
			if len(caller.throttles) != 0 || caller.distanceCalls != 1 {
				t.Fatalf("throttles=%v distance calls=%d", caller.throttles, caller.distanceCalls)
			}
			failureSeen := false
			for _, payload := range reporter.payloads {
				if strings.Contains(string(payload), `"phase":"PREFLIGHT"`) && strings.Contains(string(payload), test.wantCode) && strings.Contains(string(payload), "STATION_DISTANCE_OBSERVATION_FAILED") {
					failureSeen = true
				}
			}
			if !failureSeen {
				t.Fatal("lost child error identity")
			}
		})
	}
}
