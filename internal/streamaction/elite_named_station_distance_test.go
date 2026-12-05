package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
)

func TestEliteDockKeepsNamedSourceAcrossEveryDistanceSample(t *testing.T) {
	caller := &dockAtStationCaller{
		contactsStates: []string{"ABSENT", "ABSENT", "CONTACTS", "CONTACTS", "ABSENT", "ABSENT"},
		requestStates:  []string{"AVAILABLE", "FOCUSED", "DOCKING_ACTIVE", "DOCKING_ACTIVE"},
		flightStates:   []string{"AUTO_DOCK", "AUTO_DOCK", "AUTO_DOCK", "UNKNOWN", "UNKNOWN", "UNKNOWN", "UNKNOWN", "UNKNOWN"},
		gearStates:     []string{"OFF", "OFF", "OFF", "OFF", "OFF", "OFF", "ON", "ON"},
		rangeStates:    []string{"DENIED", "DENIED", "DENIED", "ALLOWED", "ALLOWED", "ALLOWED", "ALLOWED"},
		rangeDistances: []float64{8920, 8920, 8910, 6890, 6890, 6890, 6890},
	}
	namedCaller := CallerFunc(func(ctx context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
		if id == "elite-dangerous/request-docking-range" || id == "elite-dangerous/advance-toward-station" {
			if inputs["targetName"] != "Tesla Terminal" {
				t.Fatalf("named range source changed: %s %v", id, inputs)
			}
		}
		return caller.Call(ctx, id, inputs)
	})
	pkg, err := Load(dockAtStationPackageRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, map[string]any{"targetName": "Tesla Terminal"}, namedCaller, &fixtureReporter{})
	if err != nil || caller.advanceCalls != 1 || caller.rangeCalls != 7 || !contains(string(output), `"distanceSource":"FORWARD_NAMED_TARGET_HUD_OCR"`) || !contains(string(output), `"targetName":"Tesla Terminal"`) {
		t.Fatalf("output=%s err=%v", output, err)
	}
}

func TestEliteDockReacquiresOccludedForwardRangeWithStoppedCompassCorrection(t *testing.T) {
	for _, tc := range []struct {
		name         string
		stopped      bool
		corrections  int
		intermittent bool
	}{
		{"first correction reveals Station", true, 1, false},
		{"raised left aim reveals Station", true, 2, false},
		{"intermittent successes still admit a clearer view", true, 2, true},
		{"moving ship cannot correct", false, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := &dockAtStationCaller{
				contactsStates: []string{"ABSENT", "ABSENT", "CONTACTS", "CONTACTS", "ABSENT", "ABSENT"},
				requestStates:  []string{"AVAILABLE", "FOCUSED", "DOCKING_ACTIVE", "DOCKING_ACTIVE"},
				flightStates:   []string{"AUTO_DOCK", "AUTO_DOCK", "AUTO_DOCK", "UNKNOWN", "UNKNOWN", "UNKNOWN", "UNKNOWN", "UNKNOWN"},
				gearStates:     []string{"OFF", "OFF", "OFF", "OFF", "OFF", "OFF", "ON", "ON"},
				rangeStates:    []string{"DENIED", "DENIED", "DENIED", "ALLOWED", "ALLOWED", "ALLOWED", "ALLOWED"},
				rangeDistances: []float64{8850, 8850, 8840, 6890, 6890, 6890, 6890},
			}
			rangeMisses, speedReads, compassCalls, stageSamples := 0, 0, 0, 0
			withOcclusion := CallerFunc(func(ctx context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
				switch id {
				case "elite-dangerous/filesystem/status":
					return json.RawMessage(`{"state":"AVAILABLE","data":{"Flags":0,"Flags2":0}}`), nil
				case "elite-dangerous/ship-speed":
					speedReads++
					state := "MOVING"
					if tc.stopped {
						state = "STOPPED"
					}
					return json.Marshal(map[string]any{"profile": map[string]any{"capturedAt": fmt.Sprintf("2026-01-01T00:00:%02dZ", speedReads)}, "speed": map[string]any{"state": state}})
				case "elite-dangerous/align-station-target":
					compassCalls++
					stageSamples = 0
					wantAim := int64(0)
					if compassCalls == 2 {
						wantAim = -6
					}
					if speedReads != 2*compassCalls || inputs["dockingAimOffsetX"] != wantAim || inputs["dockingAimOffsetY"] != wantAim || inputs["alignmentPurpose"] != "DOCKING_APPROACH" || inputs["targetName"] != "Test Terminal" || inputs["controlProfile"] != "NORMAL_SPACE" {
						return nil, errors.New("unexpected Compass recovery")
					}
					return json.RawMessage(`{"completed":true,"finalPhase":"COMPLETED","stableConfirmations":3}`), nil
				case "elite-dangerous/request-docking-range":
					if inputs["targetName"] != "Test Terminal" {
						return nil, errors.New("distance source or identity changed")
					}
					if compassCalls < tc.corrections {
						stageSamples++
						reason := "TARGET_NAME_UNCONFIRMED"
						if tc.intermittent {
							switch stageSamples {
							case 2, 4:
								return json.RawMessage(`{"requestDockingRange":{"state":"DENIED","distanceMeters":8850,"evidence":{"reason":"DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"}}}`), nil
							case 3:
								rangeMisses++
								return json.RawMessage(`{"requestDockingRange":{"state":"DENIED","distanceMeters":8840,"evidence":{"reason":"DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD","unassociatedUpperRangeCount":1}}}`), nil
							}
							reason = "DISTANCE_TEXT_AMBIGUOUS"
						}
						rangeMisses++
						return json.RawMessage(fmt.Sprintf(`{"requestDockingRange":{"state":"UNKNOWN","distanceMeters":null,"evidence":{"reason":%q}}}`, reason)), nil
					}
				}
				return caller.Call(ctx, id, inputs)
			})
			pkg, err := Load(dockAtStationPackageRoot(t))
			if err != nil {
				t.Fatal(err)
			}
			output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, map[string]any{"targetName": "Test Terminal"}, withOcclusion, &fixtureReporter{})
			if !tc.stopped {
				if err == nil || !contains(err.Error(), "could not confirm stopped speed") || compassCalls != 0 || caller.advanceCalls != 0 {
					t.Fatalf("output=%s error=%v compass=%d advance=%d", output, err, compassCalls, caller.advanceCalls)
				}
				return
			}
			if err != nil || compassCalls != tc.corrections || rangeMisses != 3*tc.corrections || caller.advanceCalls != 1 || !contains(string(output), `"distanceSource":"FORWARD_NAMED_TARGET_HUD_OCR"`) {
				t.Fatalf("output=%s error=%v compass=%d misses=%d advance=%d", output, err, compassCalls, rangeMisses, caller.advanceCalls)
			}
		})
	}
}

func TestEliteRequestDockingRangeKeepsCallerSelectedPrimarySource(t *testing.T) {
	for _, named := range []bool{false, true} {
		for _, failObservation := range []bool{false, true} {
			inputs := map[string]any{}
			source := "TARGET_LOCK_HUD_OCR"
			observation := "elite-dangerous/request-docking-distance-regions"
			if named {
				inputs["targetName"] = "Tesla Terminal"
				source = "FORWARD_NAMED_TARGET_HUD_OCR"
				observation = "elite-dangerous/request-docking-named-distance-regions"
			}
			var calls []string
			caller := CallerFunc(func(_ context.Context, id string, childInputs map[string]any) (json.RawMessage, error) {
				calls = append(calls, id)
				switch id {
				case observation:
					if named && childInputs["targetName"] != "Tesla Terminal" {
						t.Fatalf("name not passed to the crop Action: %v", childInputs)
					}
					if failObservation {
						return nil, errors.New("recorded capture failure")
					}
					return json.RawMessage(`{"schemaVersion":1,"evidence":{"lineRefinement":{"reason":"TARGET_NAME_UNCONFIRMED"}}}`), nil
				case "elite-dangerous/request-docking-range-classifier":
					if named && childInputs["expectedTargetName"] != "Tesla Terminal" {
						t.Fatalf("name not passed to same-frame classifier: %v", childInputs)
					}
					if !named && childInputs["expectedTargetName"] != nil {
						t.Fatal("legacy source gained an inferred target")
					}
					return json.Marshal(map[string]any{"schemaVersion": 1, "distanceSource": source, "profile": map[string]any{}, "coordinateSpace": map[string]any{}, "region": map[string]any{}, "physicalRegion": map[string]any{}, "requestDockingRange": map[string]any{"state": "UNKNOWN"}, "evidence": map[string]any{}})
				default:
					t.Fatalf("unselected distance source invoked: %s", id)
					return nil, errors.New("unselected source")
				}
			})
			root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "request-docking-range"))
			if err != nil {
				t.Fatal(err)
			}
			pkg, err := Load(root)
			if err != nil {
				t.Fatal(err)
			}
			output, err := (Runner{}).Run(context.Background(), pkg, inputs, caller, &fixtureReporter{})
			wantCalls := []string{observation}
			if failObservation {
				if err == nil {
					t.Fatal("observation failure was hidden")
				}
			} else {
				wantCalls = append(wantCalls, "elite-dangerous/request-docking-range-classifier")
				if err != nil || !contains(string(output), `"state":"UNKNOWN"`) {
					t.Fatalf("output=%s err=%v", output, err)
				}
			}
			if !reflect.DeepEqual(calls, wantCalls) {
				t.Fatalf("calls=%v want=%v", calls, wantCalls)
			}
		}
	}
}
