package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/eventstream"
)

type leaveStationCaller struct {
	cycle                        int
	forceMassOff                 bool
	massOffAt                    int
	speedAlwaysUnknown           bool
	promptGarbageAfterLaunch     bool
	invalidUnknownSpeedValue     bool
	unknownLowSpeedFrom          int
	stopEvidenceNever            bool
	departureSpeedAlwaysLow      bool
	departureNeedsReapply        bool
	wgcFailuresAfterThrottle100  int
	wgcFailuresAfterThrottleZero int
	throttleZeroCommanded        bool
	flightPromptCalls            int
	shipStatusCalls              int
	shipSpeedCalls               int
	prepareAutoLaunchCalls       int
	queueExitCycle               int
	queueExitError               error
	soloCalls                    int
	soloError                    error
	previousGameMode             string
	reentryFlags                 int64
	reentryAddress               int64
	reentryLocationAt            string
	autoLaunchCycles             map[int]bool
	queueCycles                  map[int]bool
	dockingPromptCycles          map[int]bool
	speedByCycle                 map[int]int
	throttles                    []int
}

func (c *leaveStationCaller) isAutoLaunchCycle() bool {
	if c.autoLaunchCycles != nil {
		return c.autoLaunchCycles[c.cycle]
	}
	return c.cycle >= 2 && c.cycle <= 4
}

func (c *leaveStationCaller) visibleSpeed() (int, bool) {
	if c.departureNeedsReapply && len(c.throttles) > 0 {
		if len(c.throttles) == 1 {
			return 6, true
		}
		return 76, true
	}
	if c.speedByCycle != nil {
		value, ok := c.speedByCycle[c.cycle]
		return value, ok
	}
	values := map[int]int{3: 20, 4: 55, 9: 7, 11: 7, 12: 40, 13: 80, 14: 100, 15: 100}
	value, ok := values[c.cycle]
	return value, ok
}

func (c *leaveStationCaller) Call(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	switch id {
	case "elite-dangerous/prepare-auto-launch":
		if inputs["activateAutoLaunch"] != true {
			return nil, errors.New("leave-station did not explicitly activate Auto Launch")
		}
		c.prepareAutoLaunchCalls++
		return json.Marshal(map[string]any{
			"schemaVersion": 1, "task": "PREPARE_AUTO_LAUNCH", "completed": true,
			"controlCount": 16, "focusBaseline": "DISEMBARK", "refuelAttempted": true,
			"repairAttempted": true, "autoLaunchSelected": true,
		})
	case "elite-dangerous/flight-prompt-text":
		return nil, errors.New("workflow bypassed public flight-status Action")
	case "elite-dangerous/return-to-main-menu":
		if c.queueExitCycle != 0 {
			return nil, errors.New("station departure attempted safe exit twice")
		}
		c.queueExitCycle = c.cycle
		if c.queueExitError != nil {
			return nil, c.queueExitError
		}
		return json.RawMessage(`{"completed":true,"finalState":"MAIN_MENU","mainMenuConfirmations":2}`), nil
	case "elite-dangerous/filesystem/journal-session-tail":
		if c.queueExitCycle == 0 {
			return nil, errors.New("station departure checked the previous session before safe exit")
		}
		return json.Marshal(map[string]any{"loadGame": map[string]any{"gameMode": c.previousGameMode}})
	case "elite-dangerous/filesystem/journal-navigation-tail":
		if c.queueExitCycle == 0 {
			return nil, errors.New("station departure used Journal before calling safe exit")
		}
		event := map[string]any{"event": "Docked", "timestamp": "2026-08-12T00:00:05Z", "StarSystem": "ORIGIN", "SystemAddress": 100}
		if c.soloCalls > 0 {
			event["event"] = "Location"
			event["timestamp"] = "2026-08-12T00:05:03Z"
			if c.reentryAddress != 0 {
				event["SystemAddress"] = c.reentryAddress
			}
			if c.reentryLocationAt != "" {
				event["timestamp"] = c.reentryLocationAt
			}
		}
		return json.Marshal(map[string]any{"events": []any{event}})
	case "elite-dangerous/enter-solo-play":
		c.soloCalls++
		if c.soloError != nil {
			return nil, c.soloError
		}
		return json.RawMessage(`{"completed":true,"finalState":"SOLO_COCKPIT","gameMode":"Solo","journalTimestamp":"2026-08-12T00:05:00Z"}`), nil
	case "elite-dangerous/filesystem/status":
		if c.soloCalls != 1 {
			return nil, errors.New("station departure used reentry Status before confirming Solo session")
		}
		return json.Marshal(map[string]any{"state": "AVAILABLE", "freshness": "CURRENT", "source": map[string]any{"sourceTimestamp": "2026-08-12T00:05:09Z"}, "data": map[string]any{"GuiFocus": 0, "Flags": c.reentryFlags, "Flags2": 0}})
	case "elite-dangerous/flight-status":
		c.flightPromptCalls++
		c.cycle++
		state := "UNKNOWN"
		text := ""
		if c.isAutoLaunchCycle() {
			state = "AUTO_LAUNCH"
			text = "AUTO LAUNCH IN PROGRESS"
		} else if c.promptGarbageAfterLaunch && c.cycle >= 4 {
			text = "V0AVVM"
		}
		if c.queueCycles[c.cycle] {
			state, text = "WAITING_IN_QUEUE", "WAITING IN QUEUE"
		}
		if c.dockingPromptCycles[c.cycle] {
			state, text = "SLOW_DOWN_FOR_AUTO_DOCK", "SLOW DOWN FOR AUTO DOCK"
		}
		return json.Marshal(map[string]any{
			"flightStatus": map[string]any{"state": state},
			"source":       map[string]any{"text": text},
			"recognition":  map[string]any{"evidence": map[string]any{"capturedAt": "frame-" + strconv.Itoa(c.cycle)}},
		})
	case "elite-dangerous/ship-status":
		c.shipStatusCalls++
		state := "ON"
		massOffAt := c.massOffAt
		if massOffAt == 0 {
			massOffAt = 14
		}
		if c.forceMassOff || c.cycle >= massOffAt {
			state = "OFF"
		}
		return json.Marshal(map[string]any{"shipStatus": map[string]any{"massLock": map[string]any{"state": state}}})
	case "elite-dangerous/ship-speed":
		c.shipSpeedCalls++
		if c.throttleZeroCommanded && c.wgcFailuresAfterThrottleZero > 0 {
			c.wgcFailuresAfterThrottleZero--
			return nil, capture.Failure("SCREEN_CAPTURE_FAILED", "observer screen.readRegion failed", errors.New("capture worker unavailable"))
		}
		if len(c.throttles) > 0 && c.throttles[len(c.throttles)-1] == 100 && c.wgcFailuresAfterThrottle100 > 0 {
			c.wgcFailuresAfterThrottle100--
			return nil, capture.Failure("capture_readback_failed", "failed to create the region unordered-access view", errors.New("HRESULT 0x80070057"))
		}
		if c.throttleZeroCommanded {
			if c.stopEvidenceNever {
				return json.Marshal(map[string]any{"speed": map[string]any{
					"state": "UNKNOWN", "displayValue": nil, "rawCandidate": nil,
					"evidence": map[string]any{
						"reason": "CONSTRAINED_CONFIDENCE_LOW", "rawText": "0",
						"rawConfidence": 0.44, "constrainedText": "0",
						"constrainedConfidence": 0.44, "rawConstraintMargin": 0.0,
					},
				}})
			}
			return json.Marshal(map[string]any{"speed": map[string]any{
				"state": "STOPPED", "displayValue": 0, "rawCandidate": 0,
				"evidence": map[string]any{
					"reason": "SLASHED_ZERO_GLYPH_CONFIRMED", "rawText": "0",
					"rawConfidence": 0.28, "constrainedText": "0",
					"constrainedConfidence": 0.28, "rawConstraintMargin": 0.0,
				},
			}})
		}
		if c.departureSpeedAlwaysLow && len(c.throttles) > 0 && c.throttles[len(c.throttles)-1] == 100 {
			return json.Marshal(map[string]any{"speed": map[string]any{
				"state": "LOW_SPEED", "displayValue": nil, "rawCandidate": 9,
				"evidence": map[string]any{
					"reason": "LOW_SPEED_RANGE_CONFIRMED", "rawText": "9",
					"rawConfidence": 0.80, "constrainedText": "9",
					"constrainedConfidence": 0.80, "rawConstraintMargin": 0.0,
				},
			}})
		}
		if c.unknownLowSpeedFrom > 0 && c.cycle >= c.unknownLowSpeedFrom {
			return json.Marshal(map[string]any{"speed": map[string]any{
				"state": "UNKNOWN", "displayValue": nil, "rawCandidate": nil,
				"evidence": map[string]any{
					"reason": "CONSTRAINED_CONFIDENCE_LOW", "rawText": "7",
					"rawConfidence": 0.45, "constrainedText": "7",
					"constrainedConfidence": 0.45, "rawConstraintMargin": 0.0,
				},
			}})
		}
		state := "UNKNOWN"
		var displayValue any
		var rawCandidate any
		if speed, ok := c.visibleSpeed(); !c.speedAlwaysUnknown && ok {
			rawCandidate = speed
			if speed == 0 {
				state = "STOPPED"
				displayValue = 0
			} else if speed <= 9 {
				state = "LOW_SPEED"
			} else {
				state = "MOVING"
				displayValue = speed
			}
		} else if c.invalidUnknownSpeedValue {
			displayValue = 99
		}
		rawText := any(nil)
		constrainedText := any(nil)
		rawConfidence := 0.0
		constrainedConfidence := 0.0
		margin := 0.0
		reason := "SPEED_BOX_NOT_FOUND"
		if state != "UNKNOWN" {
			rawText = strconv.Itoa(rawCandidate.(int))
			constrainedText = rawText
			rawConfidence = 0.88
			constrainedConfidence = 0.88
			if state == "STOPPED" {
				reason = "SLASHED_ZERO_GLYPH_CONFIRMED"
			} else if state == "LOW_SPEED" {
				reason = "LOW_SPEED_RANGE_CONFIRMED"
			} else {
				reason = "MOVING_SPEED_CONFIRMED"
			}
		}
		return json.Marshal(map[string]any{"speed": map[string]any{
			"state": state, "displayValue": displayValue, "rawCandidate": rawCandidate,
			"evidence": map[string]any{
				"reason": reason, "rawText": rawText,
				"rawConfidence": rawConfidence, "constrainedText": constrainedText,
				"constrainedConfidence": constrainedConfidence, "rawConstraintMargin": margin,
			},
		}})
	case "elite-dangerous/set-throttle":
		percent, ok := inputs["percent"].(int64)
		if !ok {
			return nil, errors.New("throttle percent is not an integer")
		}
		c.throttles = append(c.throttles, int(percent))
		if percent == 0 {
			c.throttleZeroCommanded = true
		}
		control := "SetSpeedZero"
		key := "Key_X"
		selection := "0"
		if percent == 100 {
			control = "SetSpeed100"
			key = "Key_F7"
			selection = "100"
		}
		return json.Marshal(map[string]any{
			"schemaVersion": 1, "selection": selection, "control": control,
			"key": key, "activePreset": "ControlPadKeyboard", "bindingFile": "ControlPadKeyboard.4.2.binds",
			"bindingSource": "frontier-active-preset-v1", "backend": "sendinput-scancode",
			"scanCode": 31, "extended": false, "holdMs": 40,
		})
	default:
		return nil, errors.New("unexpected Action: " + id)
	}
}

type leaveStationReporter struct {
	phases     []string
	payloads   []map[string]any
	activities []string
	events     uint64
}

func (r *leaveStationReporter) Emit(_ context.Context, eventType string, payload json.RawMessage) (eventstream.Event, error) {
	r.events++
	if eventType == ActivityEventType {
		var activity struct {
			Message string `json:"message"`
			Level   string `json:"level"`
		}
		if err := json.Unmarshal(payload, &activity); err != nil {
			return eventstream.Event{}, err
		}
		r.activities = append(r.activities, activity.Message)
		return eventstream.Event{Sequence: r.events}, nil
	}
	if eventType != "action.leave-station.update" {
		return eventstream.Event{}, errors.New("unexpected event type")
	}
	var value map[string]any
	if err := json.Unmarshal(payload, &value); err != nil {
		return eventstream.Event{}, err
	}
	r.phases = append(r.phases, value["phase"].(string))
	r.payloads = append(r.payloads, value)
	return eventstream.Event{Sequence: r.events}, nil
}

func TestEliteLeaveStationWorkflowWaitsForModelThenControlsThrottle(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	caller := &leaveStationCaller{}
	reporter := &leaveStationReporter{}
	runner := Runner{Sleep: immediateSleep}
	output, err := runner.Run(context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, reporter)
	if err != nil {
		t.Fatal(err)
	}
	if string(output) != `{"completed":true,"finalCommandedThrottle":0,"finalMassLock":"OFF","finalPhase":"COMPLETED","finalStopState":"CONFIRMED","lastObservedSpeedConstrainedConfidence":0.28,"lastObservedSpeedConstrainedText":"0","lastObservedSpeedDisplayValue":0,"lastObservedSpeedRawCandidate":0,"lastObservedSpeedRawConstraintMargin":0,"lastObservedSpeedRawText":"0","lastObservedSpeedState":"STOPPED","sampleCount":18,"schemaVersion":3,"task":"LEAVE_STATION","zeroSpeedConfirmations":3}` {
		t.Fatalf("output=%s", output)
	}
	if len(caller.throttles) != 2 || caller.throttles[0] != 100 || caller.throttles[1] != 0 {
		t.Fatalf("throttles=%v", caller.throttles)
	}
	if caller.prepareAutoLaunchCalls != 1 {
		t.Fatalf("prepare Auto Launch calls=%d", caller.prepareAutoLaunchCalls)
	}
	if caller.flightPromptCalls != 15 || caller.shipStatusCalls != 15 || caller.shipSpeedCalls != 18 {
		t.Fatalf("unexpected observation calls: prompt=%d status=%d speed=%d", caller.flightPromptCalls, caller.shipStatusCalls, caller.shipSpeedCalls)
	}
	joined := strings.Join(reporter.phases, ",")
	if !strings.HasPrefix(joined, "AWAITING_AUTO_LAUNCH,AWAITING_AUTO_LAUNCH") ||
		!strings.Contains(joined, "AUTO_LAUNCH_ACTIVE") ||
		!strings.Contains(joined, "DEPARTING") || !strings.Contains(joined, "VERIFYING_STOP") ||
		!strings.HasSuffix(joined, "COMPLETED") {
		t.Fatalf("phases=%v", reporter.phases)
	}
	if len(reporter.payloads) == 0 {
		t.Fatal("leave-station emitted no payloads")
	}
	var departing map[string]any
	for _, payload := range reporter.payloads {
		if payload["commandedThrottle"] == float64(100) && payload["throttleCommand"] != nil {
			departing = payload
			break
		}
	}
	if departing == nil {
		t.Fatal("leave-station emitted no throttle-100 command payload")
	}
	if departing["commandedThrottle"] != float64(100) || departing["observedSpeedState"] != "LOW_SPEED" ||
		departing["observedSpeedDisplayValue"] != nil || departing["observedSpeedRawCandidate"] != float64(7) || departing["gateDecision"] != "HANDOVER_CONFIRMED" {
		t.Fatalf("first departing payload=%#v", departing)
	}
	completed := reporter.payloads[len(reporter.payloads)-1]
	if completed["commandedThrottle"] != float64(0) || completed["observedSpeedState"] != "STOPPED" ||
		completed["observedSpeedDisplayValue"] != float64(0) || completed["observedSpeedRawCandidate"] != float64(0) || completed["gateDecision"] != "MASS_LOCK_RELEASE_CONFIRMED" ||
		completed["stopGateDecision"] != "ZERO_SPEED_CONFIRMED" || completed["zeroSpeedConfirmations"] != float64(3) ||
		completed["observationScope"] != "SPEED_ONLY" || completed["massLock"] != "UNKNOWN" {
		t.Fatalf("completed payload=%#v", completed)
	}
}

func TestEliteLeaveStationWorkflowFailsWhenZeroSpeedIsNotVisuallyConfirmed(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	caller := &leaveStationCaller{stopEvidenceNever: true}
	reporter := &leaveStationReporter{}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, reporter,
	)
	if err == nil || !strings.Contains(err.Error(), "Zero speed was not visually confirmed after throttle 0") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.throttles) != 2 || caller.throttles[0] != 100 || caller.throttles[1] != 0 {
		t.Fatalf("throttle controls=%v", caller.throttles)
	}
	if strings.Contains(strings.Join(reporter.phases, ","), "COMPLETED") {
		t.Fatalf("unexpected completed phase=%v", reporter.phases)
	}
}

func TestEliteLeaveStationRequiresTwoCurrentConflictingDockingPrompts(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	for _, tc := range []struct {
		name       string
		conflicts  map[int]bool
		repeated   bool
		wantEvents int
	}{
		{name: "isolated docking prompt", conflicts: map[int]bool{5: true}, wantEvents: 1},
		{name: "repeated docking prompt", conflicts: map[int]bool{5: true, 6: true}, repeated: true, wantEvents: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &leaveStationCaller{dockingPromptCycles: tc.conflicts}
			reporter := &leaveStationReporter{}
			output, err := (Runner{Sleep: immediateSleep}).Run(
				context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, reporter,
			)
			if tc.repeated {
				if err == nil || !strings.Contains(err.Error(), "Two current frames showed a conflicting docking prompt") || len(caller.throttles) != 0 {
					t.Fatalf("error=%v throttle=%v", err, caller.throttles)
				}
			} else if err != nil || !contains(string(output), `"finalStopState":"CONFIRMED"`) {
				t.Fatalf("output=%s error=%v", output, err)
			}
			count := 0
			for _, event := range reporter.payloads {
				if event["gateDecision"] == "WAITING_FOR_CONSISTENT_FLIGHT_PROMPT" {
					count++
					if event["flightPromptCapturedAt"] == nil || event["commandedThrottle"] != nil || event["flightStatus"] != "SLOW_DOWN_FOR_AUTO_DOCK" {
						t.Fatalf("conflict event=%v", event)
					}
				}
			}
			if count != tc.wantEvents {
				t.Fatalf("conflict events=%d, want %d", count, tc.wantEvents)
			}
		})
	}
}

func TestEliteLeaveStationWorkflowAcceptsAutoLaunchMassLockReleaseWithoutLateFullThrottle(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	caller := &leaveStationCaller{massOffAt: 10}
	reporter := &leaveStationReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, reporter,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.throttles) != 1 || caller.throttles[0] != 0 {
		t.Fatalf("throttle controls=%v; expected only the safe 0%% command", caller.throttles)
	}
	if !strings.Contains(string(output), `"completed":true`) || !strings.Contains(string(output), `"finalMassLock":"OFF"`) {
		t.Fatalf("output=%s", output)
	}
	seenRelease := false
	for _, payload := range reporter.payloads {
		if payload["handoverEvidence"] == "AUTO_LAUNCH_MASS_LOCK_RELEASE" && payload["gateDecision"] == "MASS_LOCK_RELEASE_CONFIRMED" {
			seenRelease = true
		}
	}
	if !seenRelease {
		t.Fatalf("missing Auto Launch Mass Lock release evidence: %#v", reporter.payloads)
	}
}

func TestEliteLeaveStationQueueRequiresCurrentDepartureEvidence(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	for _, tc := range []struct {
		name          string
		resumedSpeed  int
		massOffAt     int
		wantThrottles []int
	}{
		{name: "queue prompt disappears while still stopped", massOffAt: 2000},
		{name: "game resumes Auto Launch and moves", resumedSpeed: 34, massOffAt: 17, wantThrottles: []int{100, 0}},
		{name: "game leaves Mass Lock without throttle handover", massOffAt: 15, wantThrottles: []int{0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &leaveStationCaller{
				massOffAt:        tc.massOffAt,
				autoLaunchCycles: map[int]bool{2: true, 3: true, 7: true},
				queueCycles:      map[int]bool{4: true, 5: true, 6: true},
				speedByCycle:     map[int]int{3: 24, 4: 6, 5: 0, 6: 0, 7: tc.resumedSpeed},
			}
			for cycle := 8; cycle <= 13; cycle++ {
				caller.speedByCycle[cycle] = 0
			}
			if tc.resumedSpeed > 0 {
				caller.speedByCycle[14] = 54
			}
			reporter := &leaveStationReporter{}
			output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, reporter)
			if len(tc.wantThrottles) == 0 {
				if err == nil || !strings.Contains(err.Error(), "Auto Launch visual handover was not confirmed") {
					t.Fatalf("unexpected error=%v", err)
				}
			} else if err != nil || !strings.Contains(string(output), `"finalStopState":"CONFIRMED"`) {
				t.Fatalf("output=%s error=%v", output, err)
			}
			if !slices.Equal(caller.throttles, tc.wantThrottles) {
				t.Fatalf("throttles=%v, want %v", caller.throttles, tc.wantThrottles)
			}
			if tc.resumedSpeed == 0 {
				seenQueueWait := false
				for _, payload := range reporter.payloads {
					if payload["gateDecision"] == "WAITING_FOR_QUEUE_DEPARTURE" {
						seenQueueWait = true
						if payload["handoverCandidate"] != false || payload["commandedThrottle"] != nil {
							t.Fatalf("queued flight authorized a command: %#v", payload)
						}
					}
				}
				if !seenQueueWait {
					t.Fatal("queue hold decision was not reported")
				}
			}
		})
	}
}

func TestEliteLeaveStationSafelyRecoversFromStationQueue(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	for _, tc := range []struct {
		name              string
		statusQueued      bool
		menuError         error
		soloError         error
		previousGameMode  string
		reentryFlags      int64
		reentryAddress    int64
		reentryLocationAt string
		wantError         string
		wantPhase         string
	}{
		{name: "queued prompt still visible", statusQueued: true, reentryFlags: 8, wantPhase: "COMPLETED"},
		{name: "last prompt missed", reentryFlags: 8, wantPhase: "COMPLETED"},
		{name: "exit cooldown could not be resolved", menuError: errors.New("menu remained in cooldown"), wantError: "menu remained in cooldown", wantPhase: "RETURNING_TO_MAIN_MENU"},
		{name: "Open session ends at the main menu", previousGameMode: "Open", wantError: "previous Solo session was not confirmed", wantPhase: "MAIN_MENU_CONFIRMED"},
		{name: "Solo network failure", soloError: errors.New("Solo session did not start"), wantError: "Solo session did not start", wantPhase: "ENTERING_SOLO"},
		{name: "still mass locked", reentryFlags: 65536, wantError: "did not confirm normal space", wantPhase: "VERIFYING_SOLO_REENTRY"},
		{name: "respawned docked", reentryFlags: 1, wantError: "did not confirm normal space", wantPhase: "VERIFYING_SOLO_REENTRY"},
		{name: "spawn is in another system", reentryAddress: 200, wantError: "did not match the origin System", wantPhase: "ENTERING_SOLO"},
		{name: "only old Journal position", reentryLocationAt: "2026-08-12T00:04:50Z", wantError: "did not confirm normal space", wantPhase: "VERIFYING_SOLO_REENTRY"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previousGameMode := tc.previousGameMode
			if previousGameMode == "" {
				previousGameMode = "Solo"
			}
			caller := &leaveStationCaller{
				massOffAt:         2000,
				autoLaunchCycles:  map[int]bool{2: true, 3: true},
				queueCycles:       map[int]bool{4: true, 5: true, 6: tc.statusQueued},
				speedByCycle:      map[int]int{3: 24, 4: 5, 5: 0, 6: 0},
				queueExitError:    tc.menuError,
				soloError:         tc.soloError,
				previousGameMode:  previousGameMode,
				reentryFlags:      tc.reentryFlags,
				reentryAddress:    tc.reentryAddress,
				reentryLocationAt: tc.reentryLocationAt,
			}
			start := time.Unix(0, 0)
			runner := Runner{Sleep: immediateSleep, Now: func() time.Time {
				switch caller.cycle {
				case 5:
					return start.Add(4*time.Minute - time.Millisecond)
				case 6:
					return start.Add(4 * time.Minute)
				default:
					return start
				}
			}}
			reporter := &leaveStationReporter{}
			output, err := runner.Run(context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, reporter)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) || len(caller.throttles) != 0 {
					t.Fatalf("error=%v throttles=%v", err, caller.throttles)
				}
			} else if err != nil || !slices.Equal(caller.throttles, []int{0}) || !strings.Contains(string(output), `"systemAddress":100`) || !strings.Contains(string(output), `"zeroSpeedConfirmations":3`) {
				t.Fatalf("output=%s error=%v throttles=%v", output, err, caller.throttles)
			}
			wantSoloCalls := 1
			if tc.menuError != nil || previousGameMode != "Solo" {
				wantSoloCalls = 0
			}
			if caller.queueExitCycle != 6 || caller.soloCalls != wantSoloCalls {
				t.Fatalf("exit cycle=%d Solo calls=%d", caller.queueExitCycle, caller.soloCalls)
			}
			for _, event := range reporter.payloads {
				if event["phase"] == "RETURNING_TO_MAIN_MENU" && (event["autoLaunchElapsedMs"] != float64(240000) || event["commandedThrottle"] != nil) {
					t.Fatalf("queue exit event=%#v", event)
				}
			}
			last := reporter.payloads[len(reporter.payloads)-1]
			if last["phase"] != tc.wantPhase {
				t.Fatalf("last event=%#v, want %s", last, tc.wantPhase)
			}
		})
	}
}

func TestEliteLeaveStationWorkflowSkipsFiveWGCErrorsAfterThrottle100(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	caller := &leaveStationCaller{massOffAt: 20, wgcFailuresAfterThrottle100: 5}
	reporter := &leaveStationReporter{}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, reporter,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.throttles) != 2 || caller.throttles[0] != 100 || caller.throttles[1] != 0 {
		t.Fatalf("throttle controls=%v", caller.throttles)
	}
	errorsSeen := 0
	for _, payload := range reporter.payloads {
		if payload["phase"] == "OBSERVATION_ERROR" {
			errorsSeen++
		}
	}
	if errorsSeen != 5 {
		t.Fatalf("observation errors=%d payloads=%v", errorsSeen, reporter.payloads)
	}
}

func TestEliteLeaveStationWorkflowSkipsWrappedScreenCaptureFailureWhileVerifyingStop(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	caller := &leaveStationCaller{massOffAt: 14, wgcFailuresAfterThrottleZero: 1}
	reporter := &leaveStationReporter{}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, reporter,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.throttles) != 2 || caller.throttles[0] != 100 || caller.throttles[1] != 0 {
		t.Fatalf("throttle controls=%v", caller.throttles)
	}
	found := false
	for _, payload := range reporter.payloads {
		if payload["phase"] == "OBSERVATION_ERROR" && payload["observationScope"] == "SPEED_ONLY" && payload["observationErrorCount"] == float64(1) {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing wrapped stop-verification observation error: %#v", reporter.payloads)
	}
}

func TestEliteLeaveStationWorkflowSendsThrottleZeroWhenSixthWGCErrorFailsDeparture(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	caller := &leaveStationCaller{massOffAt: 2000, wgcFailuresAfterThrottle100: 6}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, &leaveStationReporter{},
	)
	if err == nil || !strings.Contains(err.Error(), "WGC observation error limit exceeded after five skipped errors") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.throttles) != 2 || caller.throttles[0] != 100 || caller.throttles[1] != 0 {
		t.Fatalf("failure compensation throttle controls=%v", caller.throttles)
	}
}

func TestEliteLeaveStationWorkflowSendsThrottleZeroWhenDepartureMakesNoSpeedProgress(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	caller := &leaveStationCaller{massOffAt: 2000, departureSpeedAlwaysLow: true}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, &leaveStationReporter{},
	)
	if err == nil || !strings.Contains(err.Error(), "Throttle 100 produced no confirmed departure speed progress") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.throttles) != 3 || caller.throttles[0] != 100 || caller.throttles[1] != 100 || caller.throttles[2] != 0 {
		t.Fatalf("failure compensation throttle controls=%v", caller.throttles)
	}
}

func TestEliteLeaveStationWorkflowReappliesThrottleAfterMeasuredStall(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	caller := &leaveStationCaller{massOffAt: 25, departureNeedsReapply: true}
	reporter := &leaveStationReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, reporter,
	)
	if err != nil || !strings.Contains(string(output), `"finalMassLock":"OFF"`) ||
		len(caller.throttles) != 3 || caller.throttles[0] != 100 || caller.throttles[1] != 100 || caller.throttles[2] != 0 {
		t.Fatalf("output=%s error=%v throttle controls=%v", output, err, caller.throttles)
	}
	reapplied := 0
	for _, event := range reporter.payloads {
		if event["gateDecision"] == "THROTTLE_REAPPLIED_AFTER_CONFIRMED_LOW_SPEED" {
			reapplied++
			if event["observedSpeedRawCandidate"] != float64(6) || event["massLock"] != "ON" || event["throttleCommand"] == nil {
				t.Fatalf("reapplication lacks the observed speed, mass lock or input evidence: %v", event)
			}
		}
	}
	if reapplied != 1 {
		t.Fatalf("reapplication event count=%d", reapplied)
	}
}

func TestEliteLeaveStationWorkflowDoesNotReapplyThrottleForUnreadableSpeed(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	caller := &leaveStationCaller{massOffAt: 2000, unknownLowSpeedFrom: 12}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, &leaveStationReporter{},
	)
	if err == nil || !strings.Contains(err.Error(), "Throttle 100 produced no confirmed departure speed progress") ||
		len(caller.throttles) != 2 || caller.throttles[0] != 100 || caller.throttles[1] != 0 {
		t.Fatalf("error=%v throttle controls=%v", err, caller.throttles)
	}
}

func TestEliteLeaveStationWorkflowRejectsMassLockOffBeforeAutoLaunch(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	caller := &leaveStationCaller{forceMassOff: true}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, &leaveStationReporter{},
	)
	if err == nil || !strings.Contains(err.Error(), "Mass Lock became OFF before Auto Launch") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.throttles) != 0 {
		t.Fatalf("unexpected throttle controls=%v", caller.throttles)
	}
}

func TestEliteLeaveStationWorkflowDoesNotTreatUnknownSpeedAsAutoLaunchHandover(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	caller := &leaveStationCaller{massOffAt: 2000, speedAlwaysUnknown: true}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, &leaveStationReporter{},
	)
	if err == nil || !strings.Contains(err.Error(), "Auto Launch visual handover was not confirmed") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.throttles) != 0 {
		t.Fatalf("unexpected throttle controls=%v", caller.throttles)
	}
}

func TestEliteLeaveStationWorkflowDoesNotPromoteRepeatedUnknownLowSpeedEvidence(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	caller := &leaveStationCaller{
		massOffAt:           2000,
		unknownLowSpeedFrom: 9,
	}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, &leaveStationReporter{},
	)
	if err == nil || !strings.Contains(err.Error(), "Auto Launch visual handover was not confirmed") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.throttles) != 0 {
		t.Fatalf("unexpected throttle controls=%v", caller.throttles)
	}
}

func TestEliteLeaveStationWorkflowAllowsUnclassifiedPromptAfterObservedLifecycle(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	caller := &leaveStationCaller{promptGarbageAfterLaunch: true}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, &leaveStationReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(caller.throttles) != 2 || caller.throttles[0] != 100 || caller.throttles[1] != 0 {
		t.Fatalf("throttle controls=%v", caller.throttles)
	}
}

func TestEliteLeaveStationWorkflowIgnoresIsolatedLowSpeedWhileAutoLaunchVisible(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	caller := &leaveStationCaller{
		massOffAt:        2000,
		autoLaunchCycles: map[int]bool{2: true, 3: true, 4: true},
		speedByCycle:     map[int]int{3: 20, 4: 0},
	}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, &leaveStationReporter{},
	)
	if err == nil || !strings.Contains(err.Error(), "Auto Launch visual handover was not confirmed") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.throttles) != 0 {
		t.Fatalf("unexpected throttle controls=%v", caller.throttles)
	}
}

func TestEliteLeaveStationWorkflowFailsOnInconsistentSpeedEvidence(t *testing.T) {
	pkg := loadEliteLeaveStationPackage(t)
	caller := &leaveStationCaller{invalidUnknownSpeedValue: true}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), pkg, map[string]any{"stationConfirmed": true}, caller, &leaveStationReporter{},
	)
	if err == nil || !strings.Contains(err.Error(), "ship-speed returned UNKNOWN with a speed value") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.throttles) != 0 {
		t.Fatalf("unexpected throttle controls=%v", caller.throttles)
	}
}

func loadEliteLeaveStationPackage(t *testing.T) *Package {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "leave-station"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func immediateSleep(ctx context.Context, _ time.Duration) error {
	return ctx.Err()
}
