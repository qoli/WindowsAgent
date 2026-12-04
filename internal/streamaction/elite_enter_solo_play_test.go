package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

type enterSoloCaller struct {
	left, modes, sessions, cockpits []json.RawMessage
	clicks                          [][2]int64
	clock                           time.Time
	status                          json.RawMessage
	failAction                      string
	cancelWait                      bool
	hudCalls                        int
}

func soloSession(timestamp, mode, shutdown string) json.RawMessage {
	var load any
	if timestamp != "" {
		load = map[string]any{"timestamp": timestamp, "gameMode": mode}
	}
	var stopped any
	if shutdown != "" {
		stopped = shutdown
	}
	v, _ := json.Marshal(map[string]any{"state": "AVAILABLE", "loadGame": load, "shutdownTimestamp": stopped})
	return v
}

func soloModeOCR(labels ...string) json.RawMessage {
	var raw map[string]any
	_ = json.Unmarshal(menuOCR(2, labels...), &raw)
	for _, region := range raw["regions"].([]any) {
		r := region.(map[string]any)
		if r["text"] == "SOLO PLAY" {
			r["referencePoints"] = []any{
				map[string]any{"x": 850, "y": 580}, map[string]any{"x": 970, "y": 580},
				map[string]any{"x": 970, "y": 604}, map[string]any{"x": 850, "y": 604},
			}
		}
	}
	v, _ := json.Marshal(raw)
	return v
}

func validEnterSoloCaller() *enterSoloCaller {
	return &enterSoloCaller{
		left:  []json.RawMessage{menuOCR(1, "CONTINUE", "SOCIAL", "OPTIONS", "EXIT"), menuOCR(2)},
		modes: []json.RawMessage{soloModeOCR("SOLO PLAY", "OPEN PLAY", "ARENA", "TRAINING")},
		sessions: []json.RawMessage{
			soloSession("2026-01-01T00:00:00Z", "Solo", "2026-01-01T00:00:01Z"),
			soloSession("2026-01-01T00:00:03Z", "Solo", ""),
		},
		cockpits: []json.RawMessage{
			json.RawMessage(`{"cockpitHud":{"state":"PRESENT"},"profile":{"capturedAt":"2026-01-01T00:00:04Z"}}`),
			json.RawMessage(`{"cockpitHud":{"state":"PRESENT"},"profile":{"capturedAt":"2026-01-01T00:00:05Z"}}`),
		},
		status: json.RawMessage(`{"state":"AVAILABLE","freshness":"CURRENT","source":{"sourceTimestamp":"2026-01-01T00:00:03Z"},"data":{"GuiFocus":0}}`),
	}
}

func (c *enterSoloCaller) Call(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	c.clock = c.clock.Add(250 * time.Millisecond)
	if c.failAction == id {
		return nil, errors.New("SOLO_CHILD_FAILED")
	}
	switch id {
	case "elite-dangerous/game-menu-left-text-regions":
		return nextMenuOCR(&c.left), nil
	case "elite-dangerous/game-mode-text-regions":
		return nextMenuOCR(&c.modes), nil
	case "elite-dangerous/filesystem/journal-session-tail":
		return nextMenuOCR(&c.sessions), nil
	case "elite-dangerous/filesystem/status":
		return c.status, nil
	case "elite-dangerous/cockpit-hud-presence":
		c.hudCalls++
		return nextMenuOCR(&c.cockpits), nil
	case "elite-dangerous/pointer-click":
		c.clicks = append(c.clicks, [2]int64{inputs["x"].(int64), inputs["y"].(int64)})
		return json.RawMessage(`{}`), nil
	default:
		return nil, errors.New("unexpected enter-solo-play child: " + id)
	}
}

func runEnterSolo(t *testing.T, c *enterSoloCaller) (json.RawMessage, error) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "enter-solo-play"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return (Runner{
		Now: func() time.Time { return c.clock },
		Sleep: func(_ context.Context, delay time.Duration) error {
			if c.cancelWait {
				return context.Canceled
			}
			c.clock = c.clock.Add(delay)
			return nil
		},
	}).Run(context.Background(), pkg, map[string]any{}, c, &fixtureReporter{})
}

func TestEliteEnterSoloRequiresNewSessionAndTwoCockpitCaptures(t *testing.T) {
	c := validEnterSoloCaller()
	// An old Solo record and an absent cockpit cannot complete loading.
	c.sessions = append(c.sessions[:1], c.sessions...)
	c.cockpits = append([]json.RawMessage{json.RawMessage(`{"cockpitHud":{"state":"ABSENT"},"profile":{"capturedAt":"2026-01-01T00:00:03Z"}}`)}, c.cockpits...)
	output, err := runEnterSolo(t, c)
	if err != nil || !contains(string(output), `"finalState":"SOLO_COCKPIT"`) || !contains(string(output), `"soloConfirmations":2`) || c.hudCalls != 3 {
		t.Fatalf("output=%s err=%v hudCalls=%d", output, err, c.hudCalls)
	}
	if len(c.clicks) != 2 || c.clicks[0] != [2]int64{300, 360} || c.clicks[1] != [2]int64{910, 592} {
		t.Fatalf("must click only current CONTINUE then current SOLO PLAY boxes: %v", c.clicks)
	}
}

func TestEliteEnterSoloCanStartAtModeCards(t *testing.T) {
	c := validEnterSoloCaller()
	c.left = []json.RawMessage{menuOCR(2)}
	output, err := runEnterSolo(t, c)
	if err != nil || !contains(string(output), `"commandCount":1`) || len(c.clicks) != 1 || c.clicks[0] != [2]int64{910, 592} {
		t.Fatalf("output=%s err=%v clicks=%v", output, err, c.clicks)
	}
}

func TestEliteEnterSoloAcceptsMainMenuAnchorsWhenSomeLabelsAreMisread(t *testing.T) {
	c := validEnterSoloCaller()
	c.left[0] = menuOCR(1, "CONTINUE", "SDCIAL", "GAME EXTRAS", "OPTIONS", "EXXIT")
	output, err := runEnterSolo(t, c)
	if err != nil || !contains(string(output), `"finalState":"SOLO_COCKPIT"`) || len(c.clicks) != 2 || c.clicks[0] != [2]int64{300, 360} {
		t.Fatalf("output=%s err=%v clicks=%v", output, err, c.clicks)
	}
}

func TestEliteEnterSoloRejectsPartialAmbiguousAndUntrustedModeCards(t *testing.T) {
	lowConfidence := soloModeOCR("SOLO PLAY", "OPEN PLAY", "ARENA", "TRAINING")
	var raw map[string]any
	_ = json.Unmarshal(lowConfidence, &raw)
	raw["regions"].([]any)[0].(map[string]any)["recognitionConfidence"] = 0.2
	lowConfidence, _ = json.Marshal(raw)
	for name, modes := range map[string]json.RawMessage{
		"partial":   soloModeOCR("SOLO PLAY", "OPEN PLAY"),
		"duplicate": soloModeOCR("SOLO PLAY", "SOLO PLAY", "OPEN PLAY", "ARENA", "TRAINING"),
		"untrusted": lowConfidence,
		"open only": soloModeOCR("OPEN PLAY", "ARENA", "TRAINING"),
	} {
		t.Run(name, func(t *testing.T) {
			c := validEnterSoloCaller()
			c.left = []json.RawMessage{menuOCR(2)}
			c.modes = []json.RawMessage{modes}
			_, err := runEnterSolo(t, c)
			if err == nil || !contains(err.Error(), "120-second entry window") || len(c.clicks) != 0 {
				t.Fatalf("err=%v clicks=%v", err, c.clicks)
			}
		})
	}
}

func TestEliteEnterSoloRejectsOldWrongOrEndedSession(t *testing.T) {
	for _, test := range []struct {
		name, timestamp, mode, shutdown, reason string
	}{
		{"old", "2026-01-01T00:00:00Z", "Solo", "", "120-second entry window"},
		{"before click", "2026-01-01T00:00:01Z", "Solo", "", "120-second entry window"},
		{"open", "2026-01-01T00:00:03Z", "Open", "", "did not confirm Solo"},
		{"group", "2026-01-01T00:00:03Z", "Group", "", "did not confirm Solo"},
		{"ended", "2026-01-01T00:00:03Z", "Solo", "2026-01-01T00:00:04Z", "120-second entry window"},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := validEnterSoloCaller()
			c.sessions[1] = soloSession(test.timestamp, test.mode, test.shutdown)
			_, err := runEnterSolo(t, c)
			if err == nil || !contains(err.Error(), test.reason) || c.hudCalls != 0 || len(c.clicks) != 2 {
				t.Fatalf("err=%v clicks=%v hud=%d", err, c.clicks, c.hudCalls)
			}
		})
	}
}

func TestEliteEnterSoloRejectsStaleStatusAndRepeatedCockpit(t *testing.T) {
	for _, status := range []json.RawMessage{
		json.RawMessage(`{"state":"AVAILABLE","freshness":"STALE","source":{"sourceTimestamp":"2026-01-01T00:00:03Z"},"data":{"GuiFocus":0}}`),
		json.RawMessage(`{"state":"AVAILABLE","freshness":"CURRENT","source":{"sourceTimestamp":"2026-01-01T00:00:01Z"},"data":{"GuiFocus":0}}`),
		json.RawMessage(`{"state":"AVAILABLE","freshness":"CURRENT","source":{"sourceTimestamp":"2026-01-01T00:00:03Z"},"data":{"GuiFocus":1}}`),
	} {
		c := validEnterSoloCaller()
		c.status = status
		if _, err := runEnterSolo(t, c); err == nil || c.hudCalls != 0 {
			t.Fatalf("err=%v hud=%d status=%s", err, c.hudCalls, status)
		}
	}
	c := validEnterSoloCaller()
	c.cockpits = c.cockpits[:1]
	if _, err := runEnterSolo(t, c); err == nil {
		t.Fatal("repeated cockpit capture must not prove loading")
	}
}

func TestEliteEnterSoloResetsCockpitConfirmationWhenSessionChanges(t *testing.T) {
	c := validEnterSoloCaller()
	c.sessions = append(c.sessions, soloSession("2026-01-01T00:00:06Z", "Solo", ""))
	c.status = json.RawMessage(`{"state":"AVAILABLE","freshness":"CURRENT","source":{"sourceTimestamp":"2026-01-01T00:00:09Z"},"data":{"GuiFocus":0}}`)
	c.cockpits = []json.RawMessage{
		json.RawMessage(`{"cockpitHud":{"state":"PRESENT"},"profile":{"capturedAt":"2026-01-01T00:00:04Z"}}`),
		json.RawMessage(`{"cockpitHud":{"state":"PRESENT"},"profile":{"capturedAt":"2026-01-01T00:00:07Z"}}`),
		json.RawMessage(`{"cockpitHud":{"state":"PRESENT"},"profile":{"capturedAt":"2026-01-01T00:00:08Z"}}`),
	}
	output, err := runEnterSolo(t, c)
	if err != nil || c.hudCalls != 3 || !contains(string(output), `"firstCapturedAt":"2026-01-01T00:00:07Z"`) || !contains(string(output), `"journalTimestamp":"2026-01-01T00:00:06Z"`) {
		t.Fatalf("output=%s err=%v hud=%d", output, err, c.hudCalls)
	}
}

func TestEliteEnterSoloStopsOnChildFailureCancellationAndPauseMenu(t *testing.T) {
	for _, id := range []string{"elite-dangerous/filesystem/journal-session-tail", "elite-dangerous/game-menu-left-text-regions", "elite-dangerous/game-mode-text-regions", "elite-dangerous/filesystem/status", "elite-dangerous/cockpit-hud-presence"} {
		c := validEnterSoloCaller()
		c.failAction = id
		if _, err := runEnterSolo(t, c); err == nil || !contains(err.Error(), "SOLO_CHILD_FAILED") {
			t.Fatalf("id=%s err=%v", id, err)
		}
	}
	c := validEnterSoloCaller()
	c.cancelWait = true
	if _, err := runEnterSolo(t, c); !errors.Is(err, context.Canceled) || len(c.clicks) != 1 {
		t.Fatalf("err=%v clicks=%v", err, c.clicks)
	}
	c = validEnterSoloCaller()
	c.left = []json.RawMessage{menuOCR(1, "RESUME", "SOCIAL", "OPTIONS", "EXIT")}
	if _, err := runEnterSolo(t, c); err == nil || !contains(err.Error(), "not an existing game") || len(c.clicks) != 0 {
		t.Fatalf("err=%v clicks=%v", err, c.clicks)
	}
}
