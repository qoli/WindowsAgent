package scriptrunner

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

func namedDistanceRegion(text string, x, y, w, h, detection, recognition float64) map[string]any {
	region := requestDockingDistanceRegion(text, detection, recognition)
	reference := []any{
		map[string]any{"x": x, "y": y}, map[string]any{"x": x + w, "y": y},
		map[string]any{"x": x + w, "y": y + h}, map[string]any{"x": x, "y": y + h},
	}
	region["referencePoints"] = reference
	region["points"] = reference
	return region
}

func TestEliteNamedStationDistanceRequiresSameFrameIdentityAndGeometry(t *testing.T) {
	name := func(text string) map[string]any { return namedDistanceRegion(text, 965, 633, 146, 18, .86, .98) }
	distance := func(text string) map[string]any { return namedDistanceRegion(text, 1035, 612, 76, 20, .88, .99) }
	tests := []struct {
		name    string
		regions []any
		state   string
		meters  any
		reason  string
	}{
		{"allowed", []any{name("TESLA TERMINAL"), distance("7.00km")}, "ALLOWED", float64(7000), "DISPLAY_DISTANCE_BELOW_THRESHOLD"},
		{"threshold denied", []any{name("TESLA TERMINAL"), distance("7.50km")}, "DENIED", float64(7500), "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"},
		{"spaces absent", []any{name("TESLATERMINAL"), distance("9.98km")}, "DENIED", float64(9980), "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"},
		{"punctuation", []any{name("TESLA-TERMINAL"), distance("9.98km")}, "DENIED", float64(9980), "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD"},
		{"wrong letter", []any{name("TÉSLATERMINAL"), distance("7.00km")}, "UNKNOWN", nil, "TARGET_NAME_UNCONFIRMED"},
		{"different target", []any{name("TESLA TERMINAL 2"), distance("7.00km")}, "UNKNOWN", nil, "TARGET_NAME_UNCONFIRMED"},
		{"ambiguous target", []any{name("TESLA TERMINAL"), name("TESLA TERMINAL"), distance("7.00km")}, "UNKNOWN", nil, "TARGET_NAME_AMBIGUOUS"},
		{"low name confidence", []any{namedDistanceRegion("TESLA TERMINAL", 965, 633, 146, 18, .86, .74), distance("7.00km")}, "UNKNOWN", nil, "TARGET_NAME_UNCONFIRMED"},
		{"low distance confidence", []any{name("TESLA TERMINAL"), namedDistanceRegion("7.00km", 1035, 612, 76, 20, .88, .74)}, "UNKNOWN", nil, "DISTANCE_CONFIDENCE_LOW"},
		{"wrong right edge", []any{name("TESLA TERMINAL"), namedDistanceRegion("7.00km", 950, 612, 76, 20, .88, .99)}, "UNKNOWN", nil, "DISTANCE_TEXT_INVALID"},
		{"below name but offset from the left edge", []any{name("TESLA TERMINAL"), namedDistanceRegion("7.00km", 1035, 660, 76, 20, .88, .99)}, "UNKNOWN", nil, "DISTANCE_TEXT_INVALID"},
		{"indented distance below name", []any{name("TESLA TERMINAL"), namedDistanceRegion("7.00km", 983, 664, 67, 18, .90, .98)}, "ALLOWED", float64(7000), "DISPLAY_DISTANCE_BELOW_THRESHOLD"},
		{"distant second row below name", []any{name("TESLA TERMINAL"), namedDistanceRegion("5.00km", 983, 708, 67, 18, .90, .98)}, "UNKNOWN", nil, "DISTANCE_TEXT_INVALID"},
		{"above and below are ambiguous", []any{name("TESLA TERMINAL"), distance("7.00km"), namedDistanceRegion("6.00km", 983, 664, 67, 18, .90, .98)}, "UNKNOWN", nil, "DISTANCE_TEXT_AMBIGUOUS"},
		{"far above name", []any{name("TESLA TERMINAL"), namedDistanceRegion("7.00km", 1035, 550, 76, 20, .88, .99)}, "UNKNOWN", nil, "DISTANCE_TEXT_INVALID"},
		{"unrelated distance", []any{name("TESLA TERMINAL"), distance("7.00km"), namedDistanceRegion("5.00km", 800, 540, 76, 20, .99, .99)}, "ALLOWED", float64(7000), "DISPLAY_DISTANCE_BELOW_THRESHOLD"},
		{"two matching distances", []any{name("TESLA TERMINAL"), distance("7.00km"), distance("6.00km")}, "UNKNOWN", nil, "DISTANCE_TEXT_AMBIGUOUS"},
		{"missing unit", []any{name("TESLA TERMINAL"), distance("7.00")}, "UNKNOWN", nil, "DISTANCE_TEXT_INVALID"},
		{"malformed number", []any{name("TESLA TERMINAL"), distance("10-00km")}, "UNKNOWN", nil, "DISTANCE_TEXT_INVALID"},
		{"misread leading digit", []any{name("TESLA TERMINAL"), distance("i0.0km")}, "UNKNOWN", nil, "DISTANCE_TEXT_INVALID"},
		{"merged distance and altitude", []any{name("TESLA TERMINAL"), distance("10.0km 848km")}, "UNKNOWN", nil, "DISTANCE_TEXT_INVALID"},
		{"blank", []any{}, "UNKNOWN", nil, "DISTANCE_REGIONS_MISSING"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			pkg, err := scriptpackage.Load(requestDockingRangePackageRoot(t), "elite-dangerous/request-docking-range-classifier")
			if err != nil {
				t.Fatal(err)
			}
			runner, err := New(&fixtureBroker{})
			if err != nil {
				t.Fatal(err)
			}
			input := requestDockingRangeClassifierInput(test.regions)
			input["expectedTargetName"] = "Tesla Terminal"
			encoded, err := runner.Run(context.Background(), pkg, input)
			if err != nil {
				t.Fatal(err)
			}
			var result map[string]any
			if err := json.Unmarshal(encoded, &result); err != nil {
				t.Fatal(err)
			}
			gate := result["requestDockingRange"].(map[string]any)
			if result["distanceSource"] != "FORWARD_NAMED_TARGET_HUD_OCR" || gate["state"] != test.state || gate["distanceMeters"] != test.meters || gate["evidence"].(map[string]any)["reason"] != test.reason {
				t.Fatalf("unexpected named distance: %s", encoded)
			}
		})
	}
}

func TestEliteNamedStationDistanceRejectsDetachedRightAlignedAltitude(t *testing.T) {
	name := namedDistanceRegion("TEST TERMINAL", 1106, 528, 149, 18, .86, .98)
	altitude := namedDistanceRegion("846km", 1209, 491, 50, 19, .86, .84)
	actual := namedDistanceRegion("9.76km", 1123, 554, 62, 18, .88, .99)
	pkg, err := scriptpackage.Load(requestDockingRangePackageRoot(t), "elite-dangerous/request-docking-range-classifier")
	if err != nil {
		t.Fatal(err)
	}
	runner, err := New(&fixtureBroker{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		regions []any
		state   string
		meters  any
	}{
		{"altitude alone", []any{name, altitude}, "UNKNOWN", nil},
		{"altitude and station distance", []any{name, altitude, actual}, "DENIED", float64(9760)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := requestDockingRangeClassifierInput(tc.regions)
			input["expectedTargetName"] = "Test Terminal"
			encoded, err := runner.Run(context.Background(), pkg, input)
			if err != nil {
				t.Fatal(err)
			}
			var result map[string]any
			if err := json.Unmarshal(encoded, &result); err != nil {
				t.Fatal(err)
			}
			gate := result["requestDockingRange"].(map[string]any)
			detached := gate["evidence"].(map[string]any)["unassociatedUpperRangeCount"]
			if gate["state"] != tc.state || gate["distanceMeters"] != tc.meters || detached != float64(1) {
				t.Fatalf("unexpected named distance: %s", encoded)
			}
		})
	}
}
