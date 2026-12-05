package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
)

func TestEliteInterdictionDetectorRequiresTheCurrentBanner(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "interdiction-reaction-detector"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name        string
		text        string
		height      int
		confidence  float64
		outOfRegion bool
		want        string
	}{
		{name: "early submission banner", text: "THROTTLE ZERO, SUBMITTING", height: 28, confidence: 0.98, want: "true"},
		{name: "current interdiction banner", text: "SUBMITTING TO INTERDICTION", height: 26, confidence: 0.98, want: "true"},
		{name: "history reuses exact wording", text: ">Submitting to interdiction", height: 20, confidence: 0.99, want: "false"},
		{name: "nearby contact text", text: "INTERDICTION DETECTED", height: 29, confidence: 0.99, want: "false"},
		{name: "partial text", text: "ZERO, SUBMITTING", height: 28, confidence: 0.99, want: "false"},
		{name: "low recognition confidence", text: "THROTTLE ZERO, SUBMITTING", height: 28, confidence: 0.79, want: "false"},
		{name: "right edge outside requested crop", text: "SUBMITTING TO INTERDICTION", height: 26, confidence: 0.98, outOfRegion: true, want: "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			right := 1770
			if tc.outOfRegion {
				right = 1825
			}
			caller := CallerFunc(func(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
				switch id {
				case "elite-dangerous/cockpit-hud-presence":
					return json.RawMessage(`{"cockpitHud":{"state":"PRESENT"}}`), nil
				case "elite-dangerous/interdiction-alert-text-regions":
					box := map[string]any{
						"text": tc.text, "detectionConfidence": 0.8, "recognitionConfidence": tc.confidence,
						"referencePoints": []map[string]int{
							{"x": 1250, "y": 246}, {"x": right, "y": 160},
							{"x": right, "y": 160 + tc.height}, {"x": 1250, "y": 246 + tc.height},
						},
					}
					return json.Marshal(map[string]any{"regions": []any{box}})
				default:
					return nil, errors.New("unexpected child Action")
				}
			})
			input := map[string]any{"x1": 1235, "y1": 151, "x2": 1825, "y2": 283}
			result, err := (Runner{}).Run(context.Background(), pkg, input, caller, &fixtureReporter{})
			if err != nil || string(result) != tc.want {
				t.Fatalf("result=%s err=%v want=%s", result, err, tc.want)
			}
		})
	}
}

func TestEliteInterdictionReportConfirmsCurrentAlertBeforeEmitting(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "report-interdiction"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		detection  string
		want       string
		eventCount int
	}{
		{name: "banner persists", detection: "true", want: `{"schemaVersion":1,"state":"REPORTED"}`, eventCount: 1},
		{name: "banner cleared", detection: "false", want: `{"schemaVersion":1,"state":"NO_CURRENT_ALERT"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reporter := &fixtureReporter{}
			caller := CallerFunc(func(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
				if id != "elite-dangerous/interdiction-reaction-detector" || len(inputs) != 4 ||
					inputs["x1"] != int64(1235) || inputs["y1"] != int64(151) || inputs["x2"] != int64(1825) || inputs["y2"] != int64(283) {
					return nil, errors.New("unexpected report child or region")
				}
				return json.RawMessage(tc.detection), nil
			})
			result, err := (Runner{}).Run(context.Background(), pkg, map[string]any{}, caller, reporter)
			if err != nil || string(result) != tc.want || len(reporter.types) != tc.eventCount {
				t.Fatalf("result=%s err=%v events=%v", result, err, reporter.types)
			}
			if tc.eventCount != 0 && reporter.types[0] != "action.interdiction.report" {
				t.Fatalf("unexpected report event %v", reporter.types)
			}
		})
	}
}
