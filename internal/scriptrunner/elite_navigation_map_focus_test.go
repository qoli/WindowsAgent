package scriptrunner

import (
	"context"
	"encoding/json"
	"reflect"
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
		name       string
		navVisible bool
		buttons    [][2]int
		listRows   int
		want       string
	}{
		{name: "list focus", navVisible: true, listRows: 32, want: "LIST"},
		{name: "set filters focus", navVisible: true, buttons: [][2]int{{335, 450}}, listRows: 3, want: "SET_FILTERS"},
		{name: "clear filters focus", navVisible: true, buttons: [][2]int{{339, 515}}, want: "CLEAR_FILTERS"},
		{name: "galaxy map focus", navVisible: true, buttons: [][2]int{{356, 738}}, want: "GALAXY_MAP"},
		{name: "system map focus", navVisible: true, buttons: [][2]int{{361, 823}}, want: "SYSTEM_MAP"},
		{name: "competing button fills", navVisible: true, buttons: [][2]int{{356, 738}, {361, 823}}, want: "UNKNOWN"},
		{name: "competing row fill", navVisible: true, buttons: [][2]int{{356, 738}}, listRows: 32, want: "UNKNOWN"},
		{name: "no visible navigation header", buttons: [][2]int{{356, 738}}, want: "UNKNOWN"},
		{name: "no focused control", navVisible: true, listRows: 3, want: "UNKNOWN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const inactive, active = uint32(0x401200), uint32(0xFFAA00)
			nav := make([]any, 16)
			for i := range nav {
				nav[i] = inactive
				if tc.navVisible {
					nav[i] = active
				}
			}
			const buttonsWidth, buttonsHeight = 30, 377
			buttons := make([]any, buttonsWidth*buttonsHeight)
			for i := range buttons {
				buttons[i] = inactive
			}
			for _, button := range tc.buttons {
				xStart, yStart := button[0]-335, button[1]-450
				for y := yStart; y < yStart+4; y++ {
					for x := xStart; x < xStart+4; x++ {
						buttons[y*buttonsWidth+x] = active
					}
				}
			}
			strip := make([]any, 4*410)
			for i := range strip {
				strip[i] = inactive
				if i < 4*tc.listRows {
					strip[i] = active
				}
			}

			broker := &leftPanelTabBroker{pixels: map[string][]any{"475,302": nav, "335,450": buttons, "520,432": strip}}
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
			expectedRegions := [][4]int64{{475, 302, 4, 4}}
			if tc.navVisible {
				expectedRegions = append(expectedRegions, [4]int64{335, 450, buttonsWidth, buttonsHeight}, [4]int64{520, 432, 4, 410})
			}
			var regions [][4]int64
			for _, call := range broker.calls {
				regions = append(regions, [4]int64{call.arguments["x"].(int64), call.arguments["y"].(int64), call.arguments["w"].(int64), call.arguments["h"].(int64)})
			}
			if !reflect.DeepEqual(regions, expectedRegions) {
				t.Fatalf("screen regions = %v, want %v", regions, expectedRegions)
			}
		})
	}
}
