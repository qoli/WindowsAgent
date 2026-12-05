package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

type tradeVisibleCommodityCaller struct {
	ocr                 []json.RawMessage
	quantityOCR         []json.RawMessage
	cargo               []json.RawMessage
	onCargoRead         func()
	controls            []string
	clicks              []map[string]any
	exits               int
	exitDialogMayBeOpen []bool
}

func (c *tradeVisibleCommodityCaller) Call(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	switch id {
	case "elite-dangerous/commodity-market-trade-quantity-text-regions":
		if len(c.quantityOCR) == 0 {
			return nil, errors.New("missing quantity OCR fixture")
		}
		quantity := c.quantityOCR[0]
		c.quantityOCR = c.quantityOCR[1:]
		var receipt map[string]any
		if err := json.Unmarshal(quantity, &receipt); err != nil {
			return nil, err
		}
		receipt["evidence"] = map[string]any{"capturedAt": fmt.Sprintf("quantity-%d", len(c.quantityOCR))}
		return json.Marshal(receipt)
	case "elite-dangerous/commodity-market-header-text-regions", "elite-dangerous/commodity-market-list-text-regions",
		"elite-dangerous/commodity-market-text-regions", "elite-dangerous/commodity-market-trade-dialog-text-regions":
		if len(c.ocr) == 0 {
			return nil, errors.New("missing OCR fixture for " + id)
		}
		value := c.ocr[0]
		c.ocr = c.ocr[1:]
		var receipt map[string]any
		if err := json.Unmarshal(value, &receipt); err != nil {
			return nil, err
		}
		receipt["evidence"] = map[string]any{"capturedAt": fmt.Sprintf("capture-%d", len(c.ocr))}
		return json.Marshal(receipt)
	case "elite-dangerous/filesystem/cargo":
		if len(c.cargo) == 0 {
			return nil, errors.New("missing Cargo fixture")
		}
		value := c.cargo[0]
		c.cargo = c.cargo[1:]
		if c.onCargoRead != nil {
			c.onCargoRead()
		}
		return value, nil
	case "elite-dangerous/ui-control":
		control, ok := inputs["control"].(string)
		if !ok {
			return nil, errors.New("UI control is not a string")
		}
		c.controls = append(c.controls, control)
		return json.RawMessage(`{"schemaVersion":1}`), nil
	case "elite-dangerous/pointer-click":
		c.clicks = append(c.clicks, inputs)
		return json.RawMessage(`{"schemaVersion":1}`), nil
	case "elite-dangerous/exit-commodity-market":
		c.exits++
		mayBeOpen, _ := inputs["dialogMayBeOpen"].(bool)
		c.exitDialogMayBeOpen = append(c.exitDialogMayBeOpen, mayBeOpen)
		return json.RawMessage(`{"schemaVersion":1,"backCount":2,"settleMs":1800}`), nil
	default:
		return nil, errors.New("unexpected trade-visible-commodity child Action: " + id)
	}
}

func loadEliteTradeVisibleCommodityPackage(t *testing.T) *Package {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "trade-visible-commodity"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func commodityRegion(text string, x, y int) map[string]any {
	return map[string]any{
		"detectionConfidence": 0.94, "recognitionConfidence": 0.98, "text": text,
		"referencePoints": []any{
			map[string]any{"x": x, "y": y}, map[string]any{"x": x + 180, "y": y},
			map[string]any{"x": x + 180, "y": y + 30}, map[string]any{"x": x, "y": y + 30},
		},
	}
}

func commodityOCR(texts ...map[string]any) json.RawMessage {
	regions := make([]any, len(texts))
	for index := range texts {
		regions[index] = texts[index]
	}
	value, _ := json.Marshal(map[string]any{"schemaVersion": 1, "regions": regions})
	return value
}

func commodityMarketOCR(mode, commodity string) json.RawMessage {
	return commodityOCR(
		commodityRegion("COMMODITIES MARKET", 250, 170),
		commodityRegion("CREON'S STANDING", 250, 205),
		commodityRegion(mode, 270, 235),
		commodityRegion(commodity, 400, 325),
	)
}

func commodityDialogOCR(operation, commodity string) json.RawMessage {
	return commodityOCR(
		commodityRegion(operation+" COMMODITY", 550, 220),
		commodityRegion(commodity, 620, 306),
		commodityRegion(operation, 660, 585),
	)
}

func buyQuoteOCR(commodity, total, unitPrice string) json.RawMessage {
	return commodityOCR(
		commodityRegion("BUY COMMODITY", 550, 220),
		commodityRegion(commodity, 620, 306),
		commodityRegion("TOTAL SPENDING", 690, 435),
		commodityRegion(total, 690, 476),
		commodityRegion(unitPrice+" CR PER UNIT", 650, 506),
		commodityRegion("BUY", 660, 585),
	)
}

func quantityOCR(quantity string) json.RawMessage {
	return commodityOCR(commodityRegion(quantity, 675, 366))
}

func cargoFixtureWithFreshness(timestamp, commodity string, count int, freshness string) json.RawMessage {
	inventory := []any{}
	if count > 0 {
		inventory = append(inventory, map[string]any{"Name": "fixture", "Name_Localised": commodity, "Count": count, "Stolen": 0})
	}
	value, _ := json.Marshal(map[string]any{
		"schemaVersion": 1, "state": "AVAILABLE", "freshness": freshness,
		"source": map[string]any{},
		"data":   map[string]any{"timestamp": timestamp, "event": "Cargo", "Vessel": "Ship", "Count": count, "Inventory": inventory},
	})
	return value
}

func cargoFixture(timestamp, commodity string, count int) json.RawMessage {
	return cargoFixtureWithFreshness(timestamp, commodity, count, "CURRENT")
}

func multiCargoFixture(timestamp string, items ...map[string]any) json.RawMessage {
	count := 0
	inventory := make([]any, len(items))
	for index, item := range items {
		count += item["Count"].(int)
		inventory[index] = item
	}
	value, _ := json.Marshal(map[string]any{
		"schemaVersion": 1, "state": "AVAILABLE", "freshness": "CURRENT", "source": map[string]any{},
		"data": map[string]any{"timestamp": timestamp, "event": "Cargo", "Vessel": "Ship", "Count": count, "Inventory": inventory},
	})
	return value
}

func TestEliteTradeVisibleCommodityBuysExactQuantityAndRequiresNewCargo(t *testing.T) {
	caller := &tradeVisibleCommodityCaller{
		ocr: []json.RawMessage{
			commodityMarketOCR("BUY FROM MARKET", "IGNORED"), commodityOCR(), commodityOCR(commodityRegion("HYDROGEN FUEL", 400, 625)),
			commodityMarketOCR("BUY FROM MARKET", "IGNORED"), commodityOCR(), commodityOCR(commodityRegion("HYDROGEN FUEL", 400, 625)),
			buyQuoteOCR("HYDROGEN FUEL", "OCR", "1,011"), buyQuoteOCR("HYDROGEN FUEL", "0 CR", "1,011"),
			buyQuoteOCR("HYDROGEN FUEL", "3,033 CR", "1,011"), commodityOCR(), buyQuoteOCR("HYDROGEN FUEL", "3,033 CR", "1,011"),
			commodityOCR(), commodityOCR(),
		},
		quantityOCR: []json.RawMessage{quantityOCR("071"), quantityOCR("071"), quantityOCR("371"), commodityOCR(), quantityOCR("3/71")},
		cargo: []json.RawMessage{
			cargoFixtureWithFreshness("2026-08-12T09:41:00Z", "Hydrogen Fuel", 1, "UNKNOWN"),
			cargoFixture("2026-08-12T09:42:00Z", "Hydrogen Fuel", 4),
		},
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteTradeVisibleCommodityPackage(t), map[string]any{
			"operation": "BUY", "commodityName": "Hydrogen Fuel", "quantity": 3.0, "stationName": "Creon's Standing",
		}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"RIGHT", "RIGHT", "RIGHT"}
	if !equalStrings(caller.controls, want) {
		t.Fatalf("controls=%v want=%v", caller.controls, want)
	}
	if len(caller.clicks) != 2 || caller.clicks[0]["x"] != int64(490) || caller.clicks[0]["y"] != int64(640) || caller.clicks[1]["x"] != int64(750) || caller.clicks[1]["y"] != int64(600) {
		t.Fatalf("clicks=%v", caller.clicks)
	}
	if caller.exits != 1 {
		t.Fatalf("exits=%d want=1", caller.exits)
	}
	if !contains(string(output), `"beforeCount":1`) || !contains(string(output), `"afterCount":4`) ||
		!contains(string(output), `"commodityMarketAbsent":true`) {
		t.Fatalf("output=%s", output)
	}
}

func TestEliteTradeVisibleCommodityFillsMaximumBuyThenReconcilesMeasuredRemainder(t *testing.T) {
	dialog := commodityDialogOCR("BUY", "BERTRANDITE")
	caller := &tradeVisibleCommodityCaller{
		ocr: []json.RawMessage{
			commodityMarketOCR("BUY FROM MARKET", "BERTRANDITE"), commodityOCR(), commodityOCR(),
			commodityMarketOCR("BUY FROM MARKET", "BERTRANDITE"), commodityOCR(), commodityOCR(),
			dialog, dialog, dialog, dialog, dialog, dialog, commodityOCR(), commodityOCR(),
		},
		quantityOCR: []json.RawMessage{
			quantityOCR("0/752"), quantityOCR("0/752"), quantityOCR("750/752"), quantityOCR("750/752"), quantityOCR("752/752"), quantityOCR("752/752"),
		},
		cargo: []json.RawMessage{
			cargoFixture("2026-08-12T09:41:00Z", "Bertrandite", 0), cargoFixture("2026-08-12T09:42:00Z", "Bertrandite", 752),
		},
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteTradeVisibleCommodityPackage(t), map[string]any{
			"operation": "BUY", "commodityName": "Bertrandite", "quantity": 752.0, "stationName": "Creon's Standing",
		}, caller, &fixtureReporter{},
	)
	if err != nil || len(caller.clicks) != 10 || !equalStrings(caller.controls, []string{"RIGHT", "RIGHT"}) || !contains(string(output), `"quantityHoldCount":8`) {
		t.Fatalf("output=%s error=%v clicks=%v controls=%v", output, err, caller.clicks, caller.controls)
	}
	for _, hold := range caller.clicks[1:9] {
		if hold["x"] != int64(974) || hold["y"] != int64(395) || hold["holdMs"] != int64(2000) {
			t.Fatalf("point did not target quantity plus: %v", hold)
		}
	}
	if submit := caller.clicks[9]; submit["x"] != int64(750) || submit["y"] != int64(600) || submit["holdMs"] != int64(40) {
		t.Fatalf("submit click=%v", submit)
	}
}

func TestEliteTradeVisibleCommodityFailsBeforeInputOnAmbiguousExactRows(t *testing.T) {
	duplicate := commodityOCR(
		commodityRegion("COMMODITIES MARKET", 250, 170), commodityRegion("CREON'S STANDING", 250, 205),
		commodityRegion("BUY FROM MARKET", 270, 235), commodityRegion("GOLD", 400, 325), commodityRegion("GOLD", 400, 365),
	)
	caller := &tradeVisibleCommodityCaller{
		ocr: []json.RawMessage{
			commodityMarketOCR("BUY FROM MARKET", "IGNORED"), commodityOCR(), duplicate,
			commodityMarketOCR("BUY FROM MARKET", "IGNORED"), commodityOCR(), duplicate,
			commodityMarketOCR("BUY FROM MARKET", "IGNORED"), commodityOCR(), duplicate,
			commodityMarketOCR("BUY FROM MARKET", "IGNORED"), commodityOCR(), duplicate,
			commodityMarketOCR("BUY FROM MARKET", "IGNORED"), commodityOCR(), duplicate,
			commodityMarketOCR("BUY FROM MARKET", "IGNORED"), commodityOCR(), duplicate,
		},
		cargo: []json.RawMessage{cargoFixture("2026-08-12T09:41:00Z", "Gold", 0)},
	}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteTradeVisibleCommodityPackage(t), map[string]any{
			"operation": "BUY", "commodityName": "Gold", "quantity": 1, "stationName": "Creon's Standing",
		}, caller, &fixtureReporter{},
	)
	if err == nil || !contains(err.Error(), "ambiguous duplicate exact commodity") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.controls) != 0 || len(caller.clicks) != 0 {
		t.Fatalf("controls=%v clicks=%v", caller.controls, caller.clicks)
	}
}

func TestEliteTradeVisibleCommoditySellsVerifiedFullCargoWithoutQuantityInput(t *testing.T) {
	for _, test := range []struct {
		name        string
		stalePolls  int
		unconfirmed bool
		lateButton  bool
	}{
		{name: "immediate settlement"},
		{name: "late button requires a fresh pair", lateButton: true},
		{name: "settlement after former twentieth poll", stalePolls: 20},
		{name: "settlement deadline expires", stalePolls: 40, unconfirmed: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			now := time.Unix(0, 0)
			dialog := commodityDialogOCR("SELL", "SILVER")
			baseline := cargoFixture("2026-08-12T09:41:00Z", "Silver", 2)
			caller := &tradeVisibleCommodityCaller{
				ocr: []json.RawMessage{
					commodityMarketOCR("SELL TO MARKET", "SILVER"), commodityOCR(), commodityOCR(),
					commodityMarketOCR("SELL TO MARKET", "SILVER"), commodityOCR(), commodityOCR(),
					dialog, dialog,
				},
				quantityOCR: []json.RawMessage{quantityOCR("2/2"), quantityOCR("2/2")},
				cargo:       []json.RawMessage{baseline},
				onCargoRead: func() { now = now.Add(175 * time.Millisecond) },
			}
			wantReason := "SETTLED_DIALOG_ALREADY_CONFIRMED_QUANTITY_AND_BUTTON"
			if test.lateButton {
				wantReason = "EXACT_QUANTITY_AND_CURRENT_TRADE_BUTTON_CONFIRMED"
				caller.ocr[6] = commodityOCR(commodityRegion("SELL COMMODITY", 550, 220), commodityRegion("SILVER", 620, 306))
				caller.ocr = append(caller.ocr, dialog, dialog)
				caller.quantityOCR = append(caller.quantityOCR, quantityOCR("2/2"), quantityOCR("2/2"))
			}
			caller.ocr = append(caller.ocr, commodityOCR(), commodityOCR())
			for i := 0; i < test.stalePolls; i++ {
				caller.cargo = append(caller.cargo, baseline)
			}
			if !test.unconfirmed {
				caller.cargo = append(caller.cargo, cargoFixture("2026-08-12T09:42:00Z", "Silver", 0))
			}
			runner := Runner{
				Sleep: func(_ context.Context, delay time.Duration) error { now = now.Add(delay); return nil },
				Now:   func() time.Time { return now },
			}
			reporter := &fixtureReporter{}
			output, err := runner.Run(
				context.Background(), loadEliteTradeVisibleCommodityPackage(t), map[string]any{
					"operation": "SELL", "commodityName": "Silver", "quantity": 2.0, "stationName": "Creon's Standing",
				}, caller, reporter,
			)
			if len(caller.clicks) != 2 || len(caller.controls) != 0 || caller.exits != 1 || len(caller.quantityOCR) != 0 {
				t.Fatalf("clicks=%v quantity inputs=%v exits=%d unused quantity observations=%d", caller.clicks, caller.controls, caller.exits, len(caller.quantityOCR))
			}
			submissionConfirmed := false
			for _, payload := range reporter.payloads {
				if contains(string(payload), `"phase":"SUBMITTING"`) && contains(string(payload), wantReason) {
					submissionConfirmed = true
				}
			}
			if !submissionConfirmed {
				t.Fatalf("proposal did not use the expected fresh pair: %s", reporter.payloads)
			}
			if test.unconfirmed {
				if err == nil || !contains(err.Error(), "The exact new Cargo count remains unconfirmed") || !caller.exitDialogMayBeOpen[0] {
					t.Fatalf("error=%v cleanup=%v", err, caller.exitDialogMayBeOpen)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !contains(string(output), `"beforeCount":2`) || !contains(string(output), `"afterCount":0`) ||
				!contains(string(output), `"selectionEvidence":"EXACT_CURRENT_FRAME_OCR"`) ||
				!contains(string(output), `"singleCargoConfirmed":true`) || !contains(string(output), `"dialogConfirmed":true`) {
				t.Fatalf("output=%s", output)
			}
		})
	}
}

func TestEliteTradeVisibleCommodityDoesNotSubmitWrongObservedAmount(t *testing.T) {
	caller := &tradeVisibleCommodityCaller{
		ocr: []json.RawMessage{
			commodityMarketOCR("SELL TO MARKET", "SILVER"), commodityOCR(), commodityOCR(),
			commodityMarketOCR("SELL TO MARKET", "SILVER"), commodityOCR(), commodityOCR(),
			commodityDialogOCR("SELL", "SILVER"), commodityDialogOCR("SELL", "SILVER"),
		},
		quantityOCR: []json.RawMessage{quantityOCR("1/2"), quantityOCR("1/2")},
		cargo:       []json.RawMessage{cargoFixture("2026-08-12T09:41:00Z", "Silver", 2)},
	}
	for range 8 {
		caller.ocr = append(caller.ocr, commodityDialogOCR("SELL", "SILVER"))
		caller.quantityOCR = append(caller.quantityOCR, quantityOCR("1/2"))
	}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteTradeVisibleCommodityPackage(t), map[string]any{
			"operation": "SELL", "commodityName": "Silver", "quantity": 2, "stationName": "Creon's Standing",
		}, caller, &fixtureReporter{},
	)
	if err == nil || !contains(err.Error(), "did not confirm the exact commodity, operation and quantity") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.clicks) != 1 || !equalStrings(caller.controls, []string{"RIGHT"}) || caller.exits != 1 {
		t.Fatalf("clicks=%v controls=%v exits=%d", caller.clicks, caller.controls, caller.exits)
	}
}

func TestEliteTradeVisibleCommodityRejectsJoinedQuantityThatDisagreesWithQuote(t *testing.T) {
	caller := &tradeVisibleCommodityCaller{
		ocr: []json.RawMessage{
			commodityMarketOCR("BUY FROM MARKET", "HYDROGEN FUEL"), commodityOCR(), commodityOCR(),
			commodityMarketOCR("BUY FROM MARKET", "HYDROGEN FUEL"), commodityOCR(), commodityOCR(),
			buyQuoteOCR("HYDROGEN FUEL", "0 CR", "1,011"), buyQuoteOCR("HYDROGEN FUEL", "0 CR", "1,011"),
		},
		quantityOCR: []json.RawMessage{quantityOCR("071"), quantityOCR("071")},
		cargo:       []json.RawMessage{cargoFixture("2026-08-12T09:41:00Z", "Hydrogen Fuel", 0)},
	}
	for range 8 {
		caller.ocr = append(caller.ocr, buyQuoteOCR("HYDROGEN FUEL", "2,022 CR", "1,011"))
		caller.quantityOCR = append(caller.quantityOCR, quantityOCR("371"))
	}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteTradeVisibleCommodityPackage(t), map[string]any{
			"operation": "BUY", "commodityName": "Hydrogen Fuel", "quantity": 3, "stationName": "Creon's Standing",
		}, caller, &fixtureReporter{},
	)
	if err == nil || !contains(err.Error(), "did not confirm the exact commodity, operation and quantity") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.clicks) != 1 || caller.exits != 1 {
		t.Fatalf("possible transaction submission after conflicting evidence: clicks=%v", caller.clicks)
	}
}

func TestEliteTradeVisibleCommodityRejectsInsufficientSellCargo(t *testing.T) {
	caller := &tradeVisibleCommodityCaller{cargo: []json.RawMessage{cargoFixture("2026-08-12T09:41:00Z", "Hydrogen Fuel", 1)}}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteTradeVisibleCommodityPackage(t), map[string]any{
			"operation": "SELL", "commodityName": "Hydrogen Fuel", "quantity": 2, "stationName": "Creon's Standing",
		}, caller, &fixtureReporter{},
	)
	if err == nil || !contains(err.Error(), "complete single-commodity") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.controls) != 0 || caller.exits != 0 {
		t.Fatalf("controls=%v exits=%d", caller.controls, caller.exits)
	}
}

func TestEliteTradeVisibleCommodityRejectsMultipleSellCargoItemsBeforeInput(t *testing.T) {
	caller := &tradeVisibleCommodityCaller{cargo: []json.RawMessage{multiCargoFixture(
		"2026-08-12T09:41:00Z",
		map[string]any{"Name": "silver", "Name_Localised": "Silver", "Count": 2, "Stolen": 0},
		map[string]any{"Name": "gold", "Name_Localised": "Gold", "Count": 1, "Stolen": 0},
	)}}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteTradeVisibleCommodityPackage(t), map[string]any{
			"operation": "SELL", "commodityName": "Silver", "quantity": 2, "stationName": "Creon's Standing",
		}, caller, &fixtureReporter{},
	)
	if err == nil || !contains(err.Error(), "exactly one positive") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.controls) != 0 || len(caller.clicks) != 0 || caller.exits != 0 {
		t.Fatalf("controls=%v clicks=%v exits=%d", caller.controls, caller.clicks, caller.exits)
	}
}

func TestEliteTradeVisibleCommodityRejectsStolenSingleCargoBeforeInput(t *testing.T) {
	caller := &tradeVisibleCommodityCaller{cargo: []json.RawMessage{multiCargoFixture(
		"2026-08-12T09:41:00Z",
		map[string]any{"Name": "silver", "Name_Localised": "Silver", "Count": 2, "Stolen": 2},
	)}}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteTradeVisibleCommodityPackage(t), map[string]any{
			"operation": "SELL", "commodityName": "Silver", "quantity": 2, "stationName": "Creon's Standing",
		}, caller, &fixtureReporter{},
	)
	if err == nil || !contains(err.Error(), "does not accept stolen cargo") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.controls) != 0 || len(caller.clicks) != 0 || caller.exits != 0 {
		t.Fatalf("controls=%v clicks=%v exits=%d", caller.controls, caller.clicks, caller.exits)
	}
}

type exitCommodityMarketCaller struct {
	controls []string
}

func (c *exitCommodityMarketCaller) Call(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	switch id {
	case "elite-dangerous/ui-control":
		c.controls = append(c.controls, inputs["control"].(string))
		return json.RawMessage(`{"schemaVersion":1}`), nil
	case "elite-dangerous/commodity-market-header-text-regions":
		return commodityOCR(commodityRegion("COMMODITIES MARKET", 250, 170)), nil
	default:
		return nil, errors.New("unexpected exit-commodity-market child Action: " + id)
	}
}

func TestEliteExitCommodityMarketAllowsOneDialogBackBeforeLeavingServices(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "exit-commodity-market"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	caller := &exitCommodityMarketCaller{}
	output, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, map[string]any{"dialogMayBeOpen": true}, caller, &fixtureReporter{})
	if err != nil {
		t.Fatal(err)
	}
	if !equalStrings(caller.controls, []string{"BACK", "BACK", "BACK"}) || !contains(string(output), `"backCount":3`) {
		t.Fatalf("controls=%v output=%s", caller.controls, output)
	}
}
