package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

type thermalVisibleCaller struct {
	base              alignVisibleTargetCaller
	clock             time.Time
	positionDurations map[int]time.Duration
	failHeatCall      int
}

func projectionHeat(index int, state string, percent any) json.RawMessage {
	var value map[string]any
	_ = json.Unmarshal(visibleHeat(state, percent), &value)
	value["profile"] = map[string]any{"capturedAt": fmt.Sprintf("2026-01-01T00:00:%02dZ", index)}
	encoded, _ := json.Marshal(value)
	return encoded
}

func (c *thermalVisibleCaller) Call(ctx context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	c.clock = c.clock.Add(50 * time.Millisecond)
	if id == "elite-dangerous/ship-heat" && c.failHeatCall > 0 && c.base.heatIndex+1 == c.failHeatCall {
		return nil, errors.New("HEAT_CAPTURE_FAILED")
	}
	if id == "elite-dangerous/supercruise-target-position" || id == "elite-dangerous/supercruise-visible-reticle-position" {
		delay, ok := c.positionDurations[c.base.posIndex]
		if !ok {
			delay = time.Second
		}
		c.clock = c.clock.Add(delay)
	}
	return c.base.Call(ctx, id, inputs)
}

func projectionCaller(first, second int) *thermalVisibleCaller {
	c := &thermalVisibleCaller{base: alignVisibleTargetCaller{heats: []json.RawMessage{
		projectionHeat(0, "KNOWN", first), projectionHeat(1, "KNOWN", second), projectionHeat(9, "UNKNOWN", nil),
	}}}
	for index := 0; index < 8; index++ {
		c.base.positions = append(c.base.positions, visiblePosition(20, 10, 22.36))
	}
	c.base.positions = append(c.base.positions, visiblePosition(8, 6, 10), visiblePosition(7, 5, 8.6), visiblePosition(6, 4, 7.2))
	return c
}

func runProjectedAlignment(t *testing.T, c *thermalVisibleCaller) (json.RawMessage, *fixtureReporter, error) {
	t.Helper()
	reporter := &fixtureReporter{}
	output, err := (Runner{
		Now: func() time.Time { return c.clock },
		Sleep: func(_ context.Context, delay time.Duration) error {
			c.clock = c.clock.Add(delay)
			return nil
		},
	}).Run(context.Background(), loadEliteAlignVisibleTargetPackage(t), map[string]any{
		"targetName": "Example Terminal", "stopBeforeAlign": false, "heatPolicy": "RECENT_SAFE_PROJECTION",
	}, c, reporter)
	return output, reporter, err
}

func addUnknownProjectionHeat(c *thermalVisibleCaller, count int) {
	for index := 0; index < count; index++ {
		c.base.heats = append(c.base.heats, projectionHeat(10+index, "UNKNOWN", nil))
	}
}

func TestEliteVisibleHeatProjectionBridgesOcclusionWithoutInventingKnownHeat(t *testing.T) {
	c := projectionCaller(24, 24)
	output, reporter, err := runProjectedAlignment(t, c)
	if err != nil || !contains(string(output), `"heatProjectionUsed":true`) || c.base.heatIndex != 3 {
		t.Fatalf("output=%s err=%v heatReads=%d", output, err, c.base.heatIndex)
	}
	var result map[string]any
	_ = json.Unmarshal(output, &result)
	model := result["heatProjection"].(map[string]any)
	if model["allowed"] != true || model["lastKnownPercent"] != float64(24) || model["projectedUpperPercent"].(float64) >= 75 {
		t.Fatalf("projection=%v", model)
	}
	found := false
	for _, payload := range reporter.payloads {
		var event map[string]any
		_ = json.Unmarshal(payload, &event)
		if event["reason"] == "RECENT_SAFE_HEAT_PROJECTION_ACCEPTED" {
			found = true
			if event["heatState"] != "UNKNOWN" || event["heatPercent"] != nil {
				t.Fatalf("projection fabricated an observed temperature: %s", payload)
			}
		}
	}
	if !found {
		t.Fatal("projection decision is missing from durable events")
	}
}

func TestEliteVisibleHeatProjectionCoversAdaptiveDestinationPulse(t *testing.T) {
	c := projectionCaller(24, 24)
	c.base.positions[6] = visiblePosition(-179, -80, 196)
	c.base.positions[7] = visiblePosition(-175, -80, 192)
	c.base.positions[8] = visiblePosition(-171, -80, 189)
	c.base.positions = append(c.base.positions, visiblePosition(6, 4, 7.2))
	output, reporter, err := runProjectedAlignment(t, c)
	if err != nil || !contains(string(output), `"heatProjectionUsed":true`) {
		t.Fatalf("output=%s err=%v", output, err)
	}
	if !contains(joinEventPhases(reporter.payloads), `"lookaheadMs":200`) {
		t.Fatal("adaptive pulse horizon was missing from heat projection events")
	}
}

func TestEliteVisibleHeatProjectionStopsAfterPerceptionUsesItsTimeBudget(t *testing.T) {
	c := projectionCaller(24, 24)
	c.positionDurations = map[int]time.Duration{8: 25 * time.Second}
	addUnknownProjectionHeat(c, 8)
	_, reporter, err := runProjectedAlignment(t, c)
	if err == nil || !contains(err.Error(), "safe strict heat checkpoint") || len(c.base.controls) != 7 {
		t.Fatalf("err=%v controls=%v", err, c.base.controls)
	}
	if !contains(joinEventPhases(reporter.payloads), `PROJECTION_EXPIRED`) {
		t.Fatal("expired model reason was not preserved")
	}
}

func TestEliteVisibleHeatProjectionReacquiresTargetAfterSuccessfulHeatRefresh(t *testing.T) {
	c := projectionCaller(24, 24)
	c.positionDurations = map[int]time.Duration{8: 25 * time.Second}
	c.base.positions[8] = visiblePosition(20, 10, 22.36)
	c.base.positions = append(c.base.positions, visiblePosition(6, 4, 7.2))
	c.base.heats = append(c.base.heats, projectionHeat(35, "KNOWN", 24))
	output, reporter, err := runProjectedAlignment(t, c)
	if err != nil || !contains(string(output), `"completed":true`) || len(c.base.controls) != 7 || c.base.posIndex != 12 {
		t.Fatalf("output=%s err=%v controls=%v positions=%d", output, err, c.base.controls, c.base.posIndex)
	}
	if !contains(joinEventPhases(reporter.payloads), `HEAT_REFRESH_DISCARDED_PREVIOUS_TARGET_FRAME`) {
		t.Fatal("pre-refresh target was not visibly discarded")
	}
}

func TestEliteVisibleHeatProjectionRejectsRisingOrNearLimitTemperature(t *testing.T) {
	for _, temperatures := range [][2]int{{20, 40}, {70, 70}} {
		c := projectionCaller(temperatures[0], temperatures[1])
		addUnknownProjectionHeat(c, 7)
		_, reporter, err := runProjectedAlignment(t, c)
		if err == nil || !contains(err.Error(), "safe strict heat checkpoint") || len(c.base.controls) != 7 {
			t.Fatalf("temperatures=%v err=%v controls=%v", temperatures, err, c.base.controls)
		}
		if contains(joinEventPhases(reporter.payloads), `RECENT_SAFE_HEAT_PROJECTION_ACCEPTED`) {
			t.Fatalf("unsafe trend accepted: %v", temperatures)
		}
	}
}

func TestEliteVisibleHeatProjectionRequiresDistinctKnownBaseline(t *testing.T) {
	for _, kind := range []string{"none", "one", "repeated"} {
		c := projectionCaller(24, 24)
		c.base.heats = nil
		for index := 0; index < 8; index++ {
			state, percent, capture := "UNKNOWN", any(nil), index
			if kind == "one" && index == 0 || kind == "repeated" {
				state, percent, capture = "KNOWN", 24, 0
			}
			c.base.heats = append(c.base.heats, projectionHeat(capture, state, percent))
		}
		_, _, err := runProjectedAlignment(t, c)
		if err == nil || !contains(err.Error(), "safe strict heat checkpoint") || c.base.posIndex != 0 || len(c.base.controls) != 0 {
			t.Fatalf("kind=%s err=%v positionReads=%d controls=%v", kind, err, c.base.posIndex, c.base.controls)
		}
	}
}

func TestEliteVisibleHeatProjectionDoesNotHideHighHeatOrInfrastructureError(t *testing.T) {
	for _, high := range []bool{false, true} {
		c := projectionCaller(24, 24)
		if high {
			c.base.heats[2] = projectionHeat(9, "KNOWN", 90)
			addUnknownProjectionHeat(c, 7)
		} else {
			c.failHeatCall = 3
		}
		_, reporter, err := runProjectedAlignment(t, c)
		if err == nil || !high && !strings.Contains(err.Error(), "HEAT_CAPTURE_FAILED") || len(c.base.controls) != 7 {
			t.Fatalf("high=%v err=%v controls=%v", high, err, c.base.controls)
		}
		if contains(joinEventPhases(reporter.payloads), `RECENT_SAFE_HEAT_PROJECTION_ACCEPTED`) {
			t.Fatalf("high=%v was masked by an old model", high)
		}
	}
}

func TestEliteVisibleHeatProjectionInvalidatesPreviouslyUsedModelOnKnownHigh(t *testing.T) {
	c := projectionCaller(24, 24)
	c.base.positions = nil
	for index := 0; index < 20; index++ {
		c.base.positions = append(c.base.positions, visiblePosition(20, 10, 22.36))
	}
	c.base.heats = append(c.base.heats, projectionHeat(17, "KNOWN", 90))
	addUnknownProjectionHeat(c, 7)
	_, reporter, err := runProjectedAlignment(t, c)
	if err == nil || len(c.base.controls) != 15 {
		t.Fatalf("err=%v controls=%v", err, c.base.controls)
	}
	sawProjection, sawHigh := false, false
	for _, payload := range reporter.payloads {
		text := string(payload)
		if contains(text, `HIGH_HEAT_AWAITING_CONFIRMATION`) {
			sawHigh = true
		}
		if contains(text, `RECENT_SAFE_HEAT_PROJECTION_ACCEPTED`) {
			if sawHigh {
				t.Fatalf("old model survived a high observation: %s", payload)
			}
			sawProjection = true
		}
	}
	if !sawProjection || !sawHigh {
		t.Fatalf("missing expected model transitions: projection=%v high=%v", sawProjection, sawHigh)
	}
}
