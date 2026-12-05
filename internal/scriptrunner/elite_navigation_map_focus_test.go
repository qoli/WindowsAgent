package scriptrunner

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

func TestEliteNavigationGalaxyMapFocusRequiresUniqueCurrentFill(t *testing.T) {
	const actionName = "navigation-galaxy-map-focus"
	pkg, err := scriptpackage.Load(eliteActionPackageRoot(t, actionName), "elite-dangerous/"+actionName)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name          string
		navVisible    bool
		focusedButton string
		listRows      int
		want          string
	}{
		{name: "list focus", navVisible: true, listRows: 32, want: "LIST"},
		{name: "set filters focus", navVisible: true, focusedButton: "335,450", listRows: 3, want: "SET_FILTERS"},
		{name: "clear filters focus", navVisible: true, focusedButton: "339,515", want: "CLEAR_FILTERS"},
		{name: "galaxy map focus", navVisible: true, focusedButton: "356,738", want: "GALAXY_MAP"},
		{name: "system map focus", navVisible: true, focusedButton: "361,823", want: "SYSTEM_MAP"},
		{name: "competing row fill", navVisible: true, focusedButton: "356,738", listRows: 32, want: "UNKNOWN"},
		{name: "no visible navigation header", focusedButton: "356,738", want: "UNKNOWN"},
		{name: "no focused control", navVisible: true, listRows: 3, want: "UNKNOWN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pixels := make(map[string][]any)
			for _, origin := range []string{"475,302", "335,450", "339,515", "356,738", "361,823"} {
				color := uint32(0x401200)
				if origin == tc.focusedButton || (origin == "475,302" && tc.navVisible) {
					color = 0xFFAA00
				}
				region := make([]any, 16)
				for i := range region {
					region[i] = color
				}
				pixels[origin] = region
			}
			strip := make([]any, 4*410)
			for i := range strip {
				strip[i] = uint32(0x401200)
				if i < 4*tc.listRows {
					strip[i] = uint32(0xFFAA00)
				}
			}
			pixels["520,432"] = strip

			broker := &leftPanelTabBroker{pixels: pixels}
			runner, err := New(broker)
			if err != nil {
				t.Fatal(err)
			}
			output, err := runner.Run(context.Background(), pkg, map[string]any{})
			if err != nil {
				t.Fatal(err)
			}
			var focus struct{ State string }
			if err := json.Unmarshal(output, &focus); err != nil || focus.State != tc.want {
				t.Fatalf("state = %q, want %q, error = %v", focus.State, tc.want, err)
			}
			if !tc.navVisible && len(broker.calls) != 1 {
				t.Fatalf("screen calls without visible Navigation = %d, want 1", len(broker.calls))
			}
		})
	}
}
