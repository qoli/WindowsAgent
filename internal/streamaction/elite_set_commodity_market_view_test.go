package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
)

type setCommodityMarketViewCaller struct {
	mode              string
	headerModes       []string
	station           string
	clicks            []string
	optionsReads      int
	headerReads       int
	checkboxReads     int
	failAt            int
	suppressSelection bool
}

func (c *setCommodityMarketViewCaller) hasClicked(point string) bool {
	for _, click := range c.clicks {
		if click == point {
			return true
		}
	}
	return false
}

func (c *setCommodityMarketViewCaller) Call(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	switch id {
	case "elite-dangerous/commodity-market-header-text-regions":
		c.headerReads++
		station := c.station
		if station == "" {
			station = "SHAW STATION"
		}
		mode := c.mode
		if c.headerReads <= len(c.headerModes) {
			mode = c.headerModes[c.headerReads-1]
		}
		regions := []map[string]any{
			commodityRegion("COMMODITIES MARKET", 140, 70),
			commodityRegion(station, 140, 106),
			commodityRegion(mode, 250, 180),
			commodityRegion("GOODS", 368, 220),
		}
		return json.Marshal(map[string]any{"regions": regions, "evidence": map[string]any{"capturedAt": fmt.Sprintf("market-%d", c.headerReads)}})
	case "elite-dangerous/commodity-market-filter-options-text-regions":
		c.optionsReads++
		if c.optionsReads == 1 {
			return commodityOCR(), nil
		}
		return commodityOCR(commodityRegion("FILTERS", 510, 230), commodityRegion("PRESENT IN CARGO", 550, 339)), nil
	case "elite-dangerous/commodity-market-filter-checkboxes":
		c.checkboxReads++
		cleared := c.hasClicked("1100,832")
		cargo := c.hasClicked("529,354") && !c.suppressSelection
		visible := !c.hasClicked("750,832")
		options := []any{!cleared || cargo, !cleared, !cleared, !cleared}
		if !visible {
			options = []any{nil, nil, nil, nil}
		}
		return json.Marshal(map[string]any{"layoutDetected": visible, "options": options, "capturedAt": fmt.Sprintf("options-%d", c.checkboxReads)})
	case "elite-dangerous/commodity-market-filter-buttons-text-regions":
		if c.hasClicked("750,832") {
			return commodityOCR(), nil
		}
		return commodityOCR(
			commodityRegion("CANCEL", 492, 817),
			commodityRegion("APPLY", 660, 817),
			commodityRegion("CLEAR FILTERS", 1010, 817),
			commodityRegion("RESET FILTERS", 1230, 817),
		), nil
	case "elite-dangerous/pointer-click":
		if len(c.clicks)+1 == c.failAt {
			return nil, errors.New("injected pointer failure")
		}
		point := fmt.Sprintf("%d,%d", inputs["x"], inputs["y"])
		c.clicks = append(c.clicks, point)
		if point == "163,270" {
			c.mode = "BUY FROM MARKET"
		}
		if point == "163,407" {
			c.mode = "SELL TO MARKET"
		}
		return json.RawMessage(`{"schemaVersion":1}`), nil
	default:
		return nil, errors.New("unexpected market view child Action: " + id)
	}
}

func loadEliteSetCommodityMarketViewPackage(t *testing.T) *Package {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "set-commodity-market-view"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func runEliteMarketView(t *testing.T, caller *setCommodityMarketViewCaller, profile string) (json.RawMessage, error) {
	t.Helper()
	return (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSetCommodityMarketViewPackage(t),
		map[string]any{"profile": profile, "stationName": "Shaw Station"}, caller, &fixtureReporter{},
	)
}

func TestEliteSetCommodityMarketViewResetsAndConfirmsBuyControls(t *testing.T) {
	caller := &setCommodityMarketViewCaller{mode: "SELL TO MARKET"}
	output, err := runEliteMarketView(t, caller, "BUY_ALL_GOODS")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"163,270", "163,660", "1320,832", "750,832"}
	if !equalStrings(caller.clicks, want) ||
		!contains(string(output), `"clickCount":4`) ||
		!contains(string(output), `"initialMode":"SELL"`) ||
		!contains(string(output), `"finalMode":"BUY"`) ||
		!contains(string(output), `"headerObservationCount":6`) {
		t.Fatalf("clicks=%v want=%v output=%s", caller.clicks, want, output)
	}
}

func TestEliteSetCommodityMarketViewRequiresExactStationAndConsistentModeBeforeInput(t *testing.T) {
	for _, tc := range []struct {
		name   string
		caller *setCommodityMarketViewCaller
	}{
		{"wrong station", &setCommodityMarketViewCaller{mode: "BUY FROM MARKET", station: "OTHER STATION"}},
		{"changing mode", &setCommodityMarketViewCaller{headerModes: []string{
			"BUY FROM MARKET", "SELL TO MARKET", "BUY FROM MARKET", "SELL TO MARKET",
			"BUY FROM MARKET", "SELL TO MARKET", "BUY FROM MARKET", "SELL TO MARKET",
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runEliteMarketView(t, tc.caller, "BUY_ALL_GOODS")
			if err == nil || !contains(err.Error(), "exact Station and mode") || len(tc.caller.clicks) != 0 {
				t.Fatalf("error=%v clicks=%v", err, tc.caller.clicks)
			}
		})
	}
}

func TestEliteSetCommodityMarketViewSelectsAndConfirmsCargoAfterClear(t *testing.T) {
	caller := &setCommodityMarketViewCaller{mode: "BUY FROM MARKET"}
	output, err := runEliteMarketView(t, caller, "SELL_SINGLE_CARGO")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"163,407", "163,660", "1100,832", "529,354", "750,832"}
	if !equalStrings(caller.clicks, want) || !contains(string(output), `"filtersConfirmed":true`) {
		t.Fatalf("clicks=%v want=%v output=%s", caller.clicks, want, output)
	}
}

func TestEliteSetCommodityMarketViewDoesNotApplyUnconfirmedFilter(t *testing.T) {
	caller := &setCommodityMarketViewCaller{mode: "SELL TO MARKET", suppressSelection: true}
	_, err := runEliteMarketView(t, caller, "SELL_SINGLE_CARGO")
	if err == nil || !contains(err.Error(), "did not confirm the requested checkbox state") {
		t.Fatalf("error=%v", err)
	}
	if caller.hasClicked("750,832") {
		t.Fatalf("unconfirmed filter was applied: %v", caller.clicks)
	}
}

func TestEliteSetCommodityMarketViewStopsAfterPointerFailure(t *testing.T) {
	caller := &setCommodityMarketViewCaller{mode: "BUY FROM MARKET", failAt: 2}
	_, err := runEliteMarketView(t, caller, "BUY_ALL_GOODS")
	if err == nil || !contains(err.Error(), "injected pointer failure") {
		t.Fatalf("error=%v", err)
	}
	if !equalStrings(caller.clicks, []string{"163,660"}) {
		t.Fatalf("clicks after failure=%v", caller.clicks)
	}
}
