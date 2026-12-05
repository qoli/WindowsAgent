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

type returnToMenuCaller struct {
	left            []json.RawMessage
	cards           []json.RawMessage
	pauses          int
	leftPanelOpen   bool
	leftPanelCloses int
	clicks          [][2]int64
	cardReads       int
	clickReads      []int
	leftReads       int
	clickLeftReads  []int
	clock           time.Time
	failOCR         bool
	cancelWait      bool
}

func menuOCR(timestamp int, labels ...string) json.RawMessage {
	regions := []any{}
	for index, text := range labels {
		x, y, width := 200, 350+index*40, 200
		if text == "EXIT" {
			x, y, width = 168, 628, 60
		}
		regions = append(regions, map[string]any{
			"text": text, "detectionConfidence": 0.95, "recognitionConfidence": 0.95,
			"referencePoints": []any{
				map[string]any{"x": x, "y": y}, map[string]any{"x": x + width, "y": y},
				map[string]any{"x": x + width, "y": y + 20}, map[string]any{"x": x, "y": y + 20},
			},
		})
	}
	value, _ := json.Marshal(map[string]any{"regions": regions, "evidence": map[string]any{"capturedAt": fmt.Sprintf("2026-01-01T00:00:%02dZ", timestamp)}})
	return value
}

func exitCardsOCR(timestamp, mainBackground, desktopBackground int) json.RawMessage {
	var raw map[string]any
	if err := json.Unmarshal(menuOCR(timestamp, "EXIT TO MAIN MENU", "QUIT TO DESKTOP"), &raw); err != nil {
		panic(err)
	}
	for i, color := range []int{mainBackground, desktopBackground} {
		if color >= 0 {
			raw["regions"].([]any)[i].(map[string]any)["leftContext"] = map[string]any{"pixels": []int{color, color, color}}
		}
	}
	value, err := json.Marshal(raw)
	if err != nil {
		panic(err)
	}
	return value
}

func nextMenuOCR(queue *[]json.RawMessage) json.RawMessage {
	if len(*queue) == 0 {
		return menuOCR(0)
	}
	value := (*queue)[0]
	if len(*queue) > 1 {
		*queue = (*queue)[1:]
	}
	return value
}

func (c *returnToMenuCaller) Call(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	c.clock = c.clock.Add(250 * time.Millisecond)
	switch id {
	case "elite-dangerous/game-menu-left-text-regions":
		if c.failOCR {
			return nil, errors.New("OCR_REGION_FAILED")
		}
		c.leftReads++
		return nextMenuOCR(&c.left), nil
	case "elite-dangerous/game-menu-exit-text-regions":
		c.cardReads++
		return nextMenuOCR(&c.cards), nil
	case "elite-dangerous/cockpit-hud-presence":
		return json.RawMessage(`{"cockpitHud":{"state":"PRESENT"},"profile":{"capturedAt":"2026-01-01T00:00:00Z"}}`), nil
	case "elite-dangerous/left-panel-tab-state":
		if !c.leftPanelOpen {
			return json.RawMessage(`{"activeTab":{"state":"ABSENT"}}`), nil
		}
		return json.RawMessage(`{"activeTab":{"state":"NAVIGATION"},"profile":{"capturedThrough":"2026-01-01T00:00:00Z"}}`), nil
	case "elite-dangerous/close-left-panel":
		c.leftPanelCloses++
		c.leftPanelOpen = false
		return json.RawMessage(`{"closed":true,"commandSent":true}`), nil
	case "elite-dangerous/ui-control":
		if inputs["control"] != "PAUSE" || c.leftPanelOpen {
			return nil, errors.New("unexpected menu control")
		}
		c.pauses++
		return json.RawMessage(`{}`), nil
	case "elite-dangerous/pointer-click":
		c.clicks = append(c.clicks, [2]int64{inputs["x"].(int64), inputs["y"].(int64)})
		c.clickReads = append(c.clickReads, c.cardReads)
		c.clickLeftReads = append(c.clickLeftReads, c.leftReads)
		return json.RawMessage(`{}`), nil
	default:
		return nil, errors.New("unexpected return-to-main-menu child: " + id)
	}
}

func runReturnToMenu(t *testing.T, caller *returnToMenuCaller) (json.RawMessage, error) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "return-to-main-menu"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return (Runner{
		Now: func() time.Time { return caller.clock },
		Sleep: func(_ context.Context, delay time.Duration) error {
			if caller.cancelWait {
				return context.Canceled
			}
			caller.clock = caller.clock.Add(delay)
			return nil
		},
	}).Run(context.Background(), pkg, map[string]any{}, caller, &fixtureReporter{})
}

func TestEliteReturnToMenuFromCockpitUsesOnlyObservedExitBoxes(t *testing.T) {
	caller := &returnToMenuCaller{
		left: []json.RawMessage{
			menuOCR(0), menuOCR(1, "RESUME", "SOCIAL", "OPTIONS", "EXIT"), menuOCR(2, "RESUME", "SOCIAL", "OPTIONS", "EXIT"), menuOCR(3),
			menuOCR(4, "CONTINUE", "SOCIAL", "OPTIONS", "EXIT"), menuOCR(5, "CONTINUE", "SOCIAL", "OPTIONS", "EXIT"),
		},
		cards: []json.RawMessage{menuOCR(0), exitCardsOCR(2, 0xf4830a, 0x452611)},
	}
	output, err := runReturnToMenu(t, caller)
	if err != nil || !contains(string(output), `"finalState":"MAIN_MENU"`) || caller.pauses != 1 || len(caller.clicks) != 2 {
		t.Fatalf("output=%s error=%v pauses=%d clicks=%v", output, err, caller.pauses, caller.clicks)
	}
	if caller.clicks[0] != [2]int64{198, 638} || caller.clicks[1] != [2]int64{300, 360} {
		t.Fatalf("clicked something other than observed EXIT then EXIT TO MAIN MENU: %v", caller.clicks)
	}
}

func TestEliteReturnToMenuClosesConfirmedNavigationBeforePause(t *testing.T) {
	caller := &returnToMenuCaller{
		leftPanelOpen: true,
		left: []json.RawMessage{
			menuOCR(0), menuOCR(1), menuOCR(2, "RESUME", "SOCIAL", "OPTIONS", "EXIT"), menuOCR(3, "RESUME", "SOCIAL", "OPTIONS", "EXIT"), menuOCR(4),
			menuOCR(5, "CONTINUE", "SOCIAL", "OPTIONS", "EXIT"), menuOCR(6, "CONTINUE", "SOCIAL", "OPTIONS", "EXIT"),
		},
		cards: []json.RawMessage{menuOCR(0), menuOCR(1), exitCardsOCR(3, 0xf4830a, 0x452611)},
	}
	output, err := runReturnToMenu(t, caller)
	if err != nil || caller.leftPanelCloses != 1 || caller.pauses != 1 || len(caller.clicks) != 2 || !contains(string(output), `"commandCount":4`) {
		t.Fatalf("output=%s error=%v panel closes=%d pauses=%d clicks=%v", output, err, caller.leftPanelCloses, caller.pauses, caller.clicks)
	}
}

func TestEliteReturnToMenuSkipsExitWhilePauseLayoutIsMoving(t *testing.T) {
	var shifted map[string]any
	if err := json.Unmarshal(menuOCR(1, "RESUME", "SOCIAL", "OPTIONS", "EXIT"), &shifted); err != nil {
		t.Fatal(err)
	}
	exit := shifted["regions"].([]any)[3].(map[string]any)
	for _, entry := range exit["referencePoints"].([]any) {
		point := entry.(map[string]any)
		point["x"] = point["x"].(float64) + 245
		point["y"] = point["y"].(float64) - 49
	}
	moving, err := json.Marshal(shifted)
	if err != nil {
		t.Fatal(err)
	}
	settled := menuOCR(2, "RESUME", "SOCIAL", "OPTIONS", "EXIT")
	caller := &returnToMenuCaller{
		left: []json.RawMessage{
			moving, settled, settled, menuOCR(3, "RESUME", "SOCIAL", "OPTIONS", "EXIT"), menuOCR(4),
			menuOCR(5, "CONTINUE", "SOCIAL", "OPTIONS", "EXIT"), menuOCR(6, "CONTINUE", "SOCIAL", "OPTIONS", "EXIT"),
		},
		cards: []json.RawMessage{exitCardsOCR(4, 0xf4830a, 0x452611)},
	}
	output, err := runReturnToMenu(t, caller)
	if err != nil || len(caller.clicks) != 2 || caller.clicks[0] != [2]int64{198, 638} || caller.clickLeftReads[0] != 4 {
		t.Fatalf("output=%s error=%v clicks=%v left reads=%v", output, err, caller.clicks, caller.clickLeftReads)
	}
}

func TestEliteReturnToMenuWaitsForEnabledExitAfterCooldown(t *testing.T) {
	caller := &returnToMenuCaller{
		left: []json.RawMessage{
			menuOCR(1), menuOCR(2), menuOCR(3), menuOCR(4),
			menuOCR(5, "CONTINUE", "GAME EXTRAS", "OPTIONS"), menuOCR(6, "CONTINUE", "GAME EXTRAS", "OPTIONS"),
		},
		cards: []json.RawMessage{
			exitCardsOCR(1, 0xd4d3d6, 0x373639),
			exitCardsOCR(2, 0xd4d3d6, 0x373639),
			exitCardsOCR(3, -1, -1),
			exitCardsOCR(4, 0xf4830a, 0x452611),
		},
	}
	output, err := runReturnToMenu(t, caller)
	if err != nil || !contains(string(output), `"finalState":"MAIN_MENU"`) || caller.pauses != 0 ||
		len(caller.clicks) != 1 || caller.clicks[0] != [2]int64{300, 360} || caller.clickReads[0] != 4 {
		t.Fatalf("output=%s error=%v pauses=%d clicks=%v at card reads %v", output, err, caller.pauses, caller.clicks, caller.clickReads)
	}
}

func TestEliteReturnToMenuCanRetryOnlyAfterANewCooldown(t *testing.T) {
	caller := &returnToMenuCaller{
		left: []json.RawMessage{menuOCR(1)},
		cards: []json.RawMessage{
			exitCardsOCR(1, 0xf4830a, 0x452611),
			exitCardsOCR(2, 0xf4830a, 0x452611),
			exitCardsOCR(3, 0xd4d3d6, 0x373639),
			exitCardsOCR(4, 0xf4830a, 0x452611),
			exitCardsOCR(5, 0xd4d3d6, 0x373639),
			exitCardsOCR(6, 0xf4830a, 0x452611),
		},
	}
	_, err := runReturnToMenu(t, caller)
	if err == nil || !contains(err.Error(), "45-second return window") || len(caller.clicks) != 2 ||
		caller.clickReads[0] != 1 || caller.clickReads[1] != 4 {
		t.Fatalf("error=%v clicks=%v at card reads %v", err, caller.clicks, caller.clickReads)
	}
}

func TestEliteReturnToMenuAlreadyAtMainMenuSendsNoInput(t *testing.T) {
	caller := &returnToMenuCaller{left: []json.RawMessage{
		menuOCR(1, "CONTINUE", "SOCIAL", "OPTIONS", "EXIT"), menuOCR(2, "CONTINUE", "SOCIAL", "OPTIONS", "EXIT"),
	}}
	output, err := runReturnToMenu(t, caller)
	if err != nil || !contains(string(output), `"commandCount":0`) || caller.pauses != 0 || len(caller.clicks) != 0 {
		t.Fatalf("output=%s error=%v pauses=%d clicks=%v", output, err, caller.pauses, caller.clicks)
	}
}

func TestEliteReturnToMenuAcceptsDistinctiveMainLabelsWhenSharedLabelsAreUnreadable(t *testing.T) {
	caller := &returnToMenuCaller{left: []json.RawMessage{
		menuOCR(1, "CONTINUE", "GAME EXTRAS", "OPTIONS", "UNREADABLE"),
		menuOCR(2, "CONTINUE", "GAME EXTRAS", "OPTIONS"),
	}}
	output, err := runReturnToMenu(t, caller)
	if err != nil || !contains(string(output), `"mainMenuConfirmations":2`) || caller.pauses != 0 || len(caller.clicks) != 0 {
		t.Fatalf("output=%s error=%v pauses=%d clicks=%v", output, err, caller.pauses, caller.clicks)
	}
}

func TestEliteReturnToMenuRejectsRepeatedCapturePartialLabelsAndDesktopOnly(t *testing.T) {
	for _, test := range []struct {
		name   string
		caller returnToMenuCaller
	}{
		{"repeated frame", returnToMenuCaller{left: []json.RawMessage{menuOCR(1, "CONTINUE", "SOCIAL", "OPTIONS", "EXIT")}}},
		{"partial pause menu", returnToMenuCaller{left: []json.RawMessage{menuOCR(1, "RESUME", "OPTIONS", "EXIT")}}},
		{"ambiguous exit", returnToMenuCaller{left: []json.RawMessage{menuOCR(1, "RESUME", "SOCIAL", "OPTIONS", "EXIT", "EXIT")}}},
		{"desktop only", returnToMenuCaller{cards: []json.RawMessage{menuOCR(1, "QUIT TO DESKTOP")}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := runReturnToMenu(t, &test.caller)
			if err == nil || !contains(err.Error(), "45-second return window") || test.caller.pauses != 0 || len(test.caller.clicks) != 0 {
				t.Fatalf("error=%v pauses=%d clicks=%v", err, test.caller.pauses, test.caller.clicks)
			}
		})
	}
}

func TestEliteReturnToMenuStopsOnOCRErrorOrCancellation(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		caller := &returnToMenuCaller{failOCR: !cancel, cancelWait: cancel}
		_, err := runReturnToMenu(t, caller)
		if err == nil || (!cancel && !contains(err.Error(), "OCR_REGION_FAILED")) || (cancel && !errors.Is(err, context.Canceled)) || len(caller.clicks) != 0 {
			t.Fatalf("cancel=%v error=%v clicks=%v", cancel, err, caller.clicks)
		}
	}
}
