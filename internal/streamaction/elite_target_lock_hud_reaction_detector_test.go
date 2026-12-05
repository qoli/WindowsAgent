package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
)

func TestEliteTargetLockHUDReactionDetector(t *testing.T) {
	const cockpitAction = "elite-dangerous/cockpit-hud-presence"
	const compassAction = "elite-dangerous/compass"
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "target-lock-hud-reaction-detector"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name         string
		cockpit      string
		target       string
		compassError error
		right        int
		want         string
		wantError    string
		wantCalls    []string
	}{
		{
			name: "solid target in cockpit", cockpit: "PRESENT", right: 826,
			target: `{"detected":true,"presentation":"SOLID","referenceX":725,"referenceY":819}`,
			want:   "true", wantCalls: []string{cockpitAction, compassAction},
		},
		{
			name: "hollow target in cockpit", cockpit: "PRESENT", right: 826,
			target: `{"detected":true,"presentation":"HOLLOW","referenceX":710,"referenceY":800}`,
			want:   "true", wantCalls: []string{cockpitAction, compassAction},
		},
		{
			name: "no cockpit in menu", cockpit: "ABSENT", right: 826,
			want: "false", wantCalls: []string{cockpitAction},
		},
		{
			name: "no selected target", cockpit: "PRESENT", right: 826,
			target: `{"detected":false,"presentation":"UNKNOWN"}`,
			want:   "false", wantCalls: []string{cockpitAction, compassAction},
		},
		{
			name: "ambiguous marker", cockpit: "PRESENT", right: 826,
			target: `{"detected":true,"presentation":"UNKNOWN"}`,
			want:   "false", wantCalls: []string{cockpitAction, compassAction},
		},
		{
			name: "marker on the exclusive right edge", cockpit: "PRESENT", right: 826,
			target: `{"detected":true,"presentation":"SOLID","referenceX":826,"referenceY":819}`,
			want:   "false", wantCalls: []string{cockpitAction, compassAction},
		},
		{
			name: "compass absent", cockpit: "PRESENT", right: 826,
			compassError: &scriptlaunch.Error{Code: "COMPASS_NOT_VISIBLE", Cause: errors.New("no annulus")},
			want:         "false", wantCalls: []string{cockpitAction, compassAction},
		},
		{
			name: "capture transport error", cockpit: "PRESENT", right: 826,
			compassError: &scriptlaunch.Error{Code: "capture_readback_failed", Cause: errors.New("readback failed")},
			wantError:    "readback failed", wantCalls: []string{cockpitAction, compassAction},
		},
		{
			name: "registration region differs from calibrated area", right: 827,
			wantError: "input schema",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			caller := CallerFunc(func(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
				calls = append(calls, id)
				if len(inputs) != 0 {
					return nil, errors.New("expected fixed-ROI child inputs")
				}
				switch id {
				case cockpitAction:
					return json.RawMessage(`{"cockpitHud":{"state":"` + tc.cockpit + `"}}`), nil
				case compassAction:
					if tc.compassError != nil {
						return nil, tc.compassError
					}
					return json.RawMessage(`{"target":` + tc.target + `}`), nil
				default:
					return nil, errors.New("unexpected detector child")
				}
			})
			input := map[string]any{"x1": 634, "y1": 723, "x2": tc.right, "y2": 915}
			output, err := (Runner{}).Run(context.Background(), pkg, input, caller, &fixtureReporter{})
			if tc.wantError == "" {
				if err != nil || string(output) != tc.want {
					t.Fatalf("detector output=%s, error=%v, want root Boolean %s", output, err, tc.want)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) || len(output) != 0 {
				t.Fatalf("detector output=%s, error=%v, want %q", output, err, tc.wantError)
			}
			if !slices.Equal(calls, tc.wantCalls) {
				t.Fatalf("calls=%v, want %v", calls, tc.wantCalls)
			}
		})
	}
}
