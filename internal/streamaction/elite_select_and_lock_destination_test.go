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

type navigationSample struct {
	rows       []map[string]any
	focus      map[string]any
	artifactID string
}

type selectAndLockDestinationCaller struct {
	contacts   []string
	regions    []navigationSample
	buttons    []json.RawMessage
	details    []json.RawMessage
	controls   []string
	captures   int
	focus      map[string]any
	focusCalls int
}

func navigationCaptureTime(capture int) string {
	return time.Date(2026, 1, 1, 0, 0, capture, 0, time.UTC).Format(time.RFC3339Nano)
}

func navigationCaptureFrame(processID int) map[string]any {
	return map[string]any{"width": 1920, "height": 1080, "foreground": map[string]any{"processId": processID, "executableName": "EliteDangerous64.exe"}}
}

func (c *selectAndLockDestinationCaller) Call(_ context.Context, id string, inputs map[string]any) (json.RawMessage, error) {
	switch id {
	case "elite-dangerous/left-panel-tab-state":
		if len(c.contacts) == 0 {
			return nil, errors.New("unexpected Contacts observation")
		}
		state := c.contacts[0]
		c.contacts = c.contacts[1:]
		return json.Marshal(map[string]any{"activeTab": map[string]any{"state": state}})
	case "elite-dangerous/navigation-list-text-regions":
		if len(c.regions) == 0 {
			return nil, errors.New("unexpected Navigation OCR observation")
		}
		sample := c.regions[0]
		c.regions = c.regions[1:]
		c.captures++
		c.focus = sample.focus
		artifact := sample.artifactID
		if artifact == "" {
			artifact = fmt.Sprintf("capture-%d", c.captures)
		}
		return json.Marshal(map[string]any{
			"schemaVersion": 1, "regions": sample.rows,
			"evidence": map[string]any{"artifactId": artifact, "capturedAt": navigationCaptureTime(c.captures * 2), "frame": navigationCaptureFrame(123)},
		})
	case "elite-dangerous/navigation-focused-row":
		if c.focus == nil {
			return nil, errors.New("unexpected Navigation focused-row observation")
		}
		c.focusCalls++
		value := map[string]any{
			"schemaVersion": 1,
			"evidence":      map[string]any{"capturedAt": navigationCaptureTime(c.captures*2 + 1), "frame": navigationCaptureFrame(123)},
		}
		for key, item := range c.focus {
			value[key] = item
		}
		c.focus = nil
		return json.Marshal(value)
	case "elite-dangerous/lock-destination-button-state":
		if len(c.buttons) == 0 {
			return nil, errors.New("unexpected lock button observation")
		}
		value := c.buttons[0]
		c.buttons = c.buttons[1:]
		return value, nil
	case "elite-dangerous/lock-destination-text-regions":
		if len(c.details) == 0 {
			return nil, errors.New("unexpected lock detail observation")
		}
		value := c.details[0]
		c.details = c.details[1:]
		return value, nil
	case "elite-dangerous/ui-control":
		control, ok := inputs["control"].(string)
		if !ok {
			return nil, errors.New("UI control is not a string")
		}
		c.controls = append(c.controls, control)
		return json.RawMessage(`{"schemaVersion":1}`), nil
	default:
		return nil, errors.New("unexpected select-and-lock-destination child Action: " + id)
	}
}

func navigationSampleRows(regions ...map[string]any) navigationSample {
	if regions == nil {
		regions = []map[string]any{}
	}
	return navigationSample{rows: regions}
}

func navigationFocusBand(y, rightRise int) map[string]any {
	start := (y - 320) / 3
	return map[string]any{
		"state": "FOCUSED", "reason": "UNIQUE_HIGHLIGHT_BAND", "candidateCount": 1,
		"row": map[string]any{
			"start": start, "end": start + 10, "contrast": 110.0,
			"referencePoints": []map[string]int{
				{"x": 440, "y": y - 1}, {"x": 1280, "y": y - rightRise - 1},
				{"x": 1280, "y": y - rightRise + 31}, {"x": 440, "y": y + 31},
			},
		},
	}
}

func navigationSampleRow(text string, x, y, width, height, rightRise int, context map[string]any) map[string]any {
	points := []map[string]int{
		{"x": x, "y": y}, {"x": x + width, "y": y - rightRise},
		{"x": x + width, "y": y + height - rightRise}, {"x": x, "y": y + height},
	}
	return map[string]any{
		"detectionConfidence": 0.92, "recognitionConfidence": 0.98, "text": text,
		"points": points, "referencePoints": points, "leftContext": context,
	}
}

func navigationTargetRow(text string) navigationSample {
	return navigationSampleRows(navigationSampleRow(text, 520, 480, 180, 30, 0,
		map[string]any{"x": 519, "y": 495, "w": 1, "h": 1, "pixels": []int{0}},
	))
}

func navigationRows(targetText string, targetY int, focusedText string, focusedY int) navigationSample {
	row := func(text string, y int, focused bool) map[string]any {
		pixel := 0
		if focused {
			pixel = 0xff9000
		}
		return navigationSampleRow(text, 520, y, 180, 30, 0,
			map[string]any{"x": 519, "y": y + 15, "w": 1, "h": 1, "pixels": []int{pixel}},
		)
	}
	regions := []map[string]any{row(targetText, targetY, targetText == focusedText)}
	if targetText != focusedText {
		regions = append(regions, row(focusedText, focusedY, true))
	}
	sample := navigationSampleRows(regions...)
	if !contains(targetText, "<") && !contains(targetText, ">") {
		sample.focus = navigationFocusBand(focusedY, 0)
	}
	return sample
}

func navigationRowsWithContextFill(targetText string, targetY int, targetSamples int, otherText string, otherY int, otherSamples int, focusY int) navigationSample {
	row := func(text string, y int, orangeSamples int) map[string]any {
		pixels := make([]int, 80)
		for index := 0; index < orangeSamples && index < 10; index++ {
			pixels[index*8] = 0xff9000
		}
		return navigationSampleRow(text, 520, y, 180, 30, 0,
			map[string]any{"x": 440, "y": y + 15, "w": 80, "h": 1, "pixels": pixels},
		)
	}
	sample := navigationSampleRows(row(targetText, targetY, targetSamples), row(otherText, otherY, otherSamples))
	sample.focus = navigationFocusBand(focusY, 0)
	return sample
}

func navigationMenuRows(targetText string, focusedIndex int, locked bool) navigationSample {
	texts := []string{"LHS 178", "NAV BEACON", "UNEXPLORED A", "UNEXPLORED B", "LAVOISIER'S HORIZON", "UNEXPLORED C", "UNEXPLORED D", "UNEXPLORED E", targetText}
	regions := make([]map[string]any, 0, len(texts))
	for index, text := range texts {
		pixel := 0
		if index == focusedIndex {
			pixel = 0xff9000
		}
		if locked && text == targetText {
			text = "< " + text + " >"
		}
		y := 330 + index*40
		regions = append(regions, navigationSampleRow(text, 520, y, 280, 30, 0,
			map[string]any{"x": 519, "y": y + 15, "w": 1, "h": 1, "pixels": []int{pixel}},
		))
	}
	sample := navigationSampleRows(regions...)
	if !locked {
		sample.focus = navigationFocusBand(330+focusedIndex*40, 0)
	}
	return sample
}

func loadEliteSelectAndLockDestinationPackage(t *testing.T) *Package {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "select-and-lock-destination"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func TestEliteSelectAndLockDestinationMovesHighlightBeforeSelectingTarget(t *testing.T) {
	caller := &selectAndLockDestinationCaller{
		contacts: []string{"ABSENT", "ABSENT", "NAVIGATION", "NAVIGATION", "ABSENT", "ABSENT"},
		regions: []navigationSample{
			navigationRows("MOONGLOW CITY", 460, "< NAV BEACON >", 520), navigationRows("MOONGLOW CITY", 460, "< NAV BEACON >", 520),
			navigationRows("MOONGLOW CITY", 460, "MOONGLOW CITY", 460), navigationRows("MOONGLOW CITY", 460, "MOONGLOW CITY", 460),
			navigationRows("< MOONGLOW CITY >", 460, "< MOONGLOW CITY >", 460), navigationRows("< MOONGLOW CITY >", 460, "< MOONGLOW CITY >", 460),
		},
		buttons: []json.RawMessage{lockDestinationButton("FOCUSED"), lockDestinationButton("FOCUSED")},
		details: []json.RawMessage{lockDestinationOCR("LOCK DESTINATION"), lockDestinationOCR("LOCK DESTINATION")},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": "MOONGLOW CITY"}, caller, reporter,
	)
	if err != nil {
		t.Fatal(err)
	}
	wantControls := []string{"FOCUS_LEFT_PANEL", "UP", "SELECT", "SELECT", "FOCUS_LEFT_PANEL"}
	if !equalStrings(caller.controls, wantControls) {
		t.Fatalf("controls=%v want=%v", caller.controls, wantControls)
	}
	if !contains(string(output), `"result":"ACQUIRED"`) || !contains(string(output), `"navigationCount":1`) || !contains(string(output), `"rowSelectSent":true`) || !contains(string(output), `"lockSelectSent":true`) || !contains(string(output), `"restoredView":true`) {
		t.Fatalf("output=%s", output)
	}
	timedFocusReads := 0
	for _, payload := range reporter.payloads {
		var event struct {
			Phase       string
			Observation struct {
				FocusObservationElapsedMs *int
			}
		}
		if err := json.Unmarshal(payload, &event); err != nil {
			t.Fatal(err)
		}
		if event.Phase == "LOCATING_TARGET" && event.Observation.FocusObservationElapsedMs != nil {
			if *event.Observation.FocusObservationElapsedMs < 0 {
				t.Fatalf("negative focus observation time: %s", payload)
			}
			timedFocusReads++
		}
	}
	if timedFocusReads != 4 {
		t.Fatalf("timed focus reads=%d, want 4", timedFocusReads)
	}
}

func TestEliteSelectAndLockDestinationBridgesAnIsolatedUnreadableFrame(t *testing.T) {
	const target = "SHAW STATION"
	visible := navigationRows(target, 480, "LHS 6050", 530)
	missingFocus := visible
	missingFocus.focus = map[string]any{"state": "UNKNOWN", "reason": "FOCUSED_ROW_NOT_VISIBLE", "candidateCount": 0, "row": nil}
	focused := navigationRows(target, 480, target, 480)
	firstBracket := navigationRows("< SHAW STATION", 480, "< SHAW STATION", 480)
	secondBracket := navigationRows("SHAW STATION >", 480, "SHAW STATION >", 480)
	caller := &selectAndLockDestinationCaller{
		contacts: []string{"NAVIGATION", "NAVIGATION", "ABSENT", "ABSENT"},
		regions: []navigationSample{
			visible, missingFocus, visible, focused, focused,
			firstBracket, focused, secondBracket,
		},
		buttons: []json.RawMessage{lockDestinationButton("FOCUSED"), lockDestinationButton("FOCUSED")},
		details: []json.RawMessage{lockDestinationOCR("LOCK DESTINATION"), lockDestinationOCR("LOCK DESTINATION")},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": target}, caller, reporter,
	)
	if err != nil {
		t.Fatal(err)
	}
	if !equalStrings(caller.controls, []string{"UP", "SELECT", "SELECT", "FOCUS_LEFT_PANEL"}) || !contains(string(output), `"result":"ACQUIRED"`) {
		t.Fatalf("controls=%v output=%s", caller.controls, output)
	}
	for _, expected := range []struct{ phase, artifact string }{
		{"LOCATING_TARGET", "capture-3"}, {"VERIFYING_LOCK", "capture-8"},
	} {
		found := false
		for _, payload := range reporter.payloads {
			event := string(payload)
			if contains(event, `"phase":"`+expected.phase+`"`) && contains(event, `"captureArtifactId":"`+expected.artifact+`"`) && contains(event, `"bridgedSamples":1`) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("%s did not report the gap followed by fresh evidence for %s", expected.phase, expected.artifact)
		}
	}
}

func TestEliteSelectAndLockDestinationRequiresDistinctAgreeingDirection(t *testing.T) {
	const target = "SHAW STATION"
	up := navigationRows(target, 480, "LHS 6050", 530)
	otherBandBelowTarget := navigationRows(target, 480, "LHS 6050", 580)
	down := navigationRows(target, 480, "LHS 6050", 440)
	unknown := navigationTargetRow("LHS 6050")
	duplicate := up
	duplicate.artifactID = "reused"
	straddling := navigationSampleRows(navigationSampleRow(target, 520, 480, 180, 30, 45, nil))
	straddling.focus = navigationFocusBand(480, 0)
	double := up
	double.focus = map[string]any{"state": "UNKNOWN", "reason": "FOCUSED_ROW_NOT_UNIQUE", "candidateCount": 2, "row": nil}
	stale := up
	stale.focus = navigationFocusBand(530, 0)
	stale.focus["evidence"] = map[string]any{"capturedAt": navigationCaptureTime(0), "frame": navigationCaptureFrame(123)}
	for name, samples := range map[string][]navigationSample{
		"opposite direction after gap":                {up, unknown, down, unknown},
		"other focused band in same direction":        {up, otherBandBelowTarget, up, otherBandBelowTarget},
		"same capture cannot confirm":                 {duplicate, duplicate, duplicate, duplicate},
		"two unreadable frames separate observations": {up, unknown, unknown, up},
		"straddling text centerline":                  {straddling, straddling, straddling, straddling},
		"double highlight resets confirmation":        {up, double, up, double},
		"focus capture predates text capture":         {stale, stale, stale, stale},
	} {
		t.Run(name, func(t *testing.T) {
			caller := &selectAndLockDestinationCaller{contacts: []string{"NAVIGATION", "NAVIGATION"}, regions: samples}
			_, err := (Runner{Sleep: immediateSleep}).Run(
				context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": target}, caller, &fixtureReporter{},
			)
			if err == nil || !contains(err.Error(), "named Navigation target did not produce two agreeing current observations") || len(caller.controls) != 0 {
				t.Fatalf("controls=%v error=%v", caller.controls, err)
			}
		})
	}
}

func TestEliteSelectAndLockDestinationRejectsMismatchedFocusForeground(t *testing.T) {
	const target = "SHAW STATION"
	visible := navigationRows(target, 480, "LHS 6050", 530)
	visible.focus["evidence"] = map[string]any{"capturedAt": navigationCaptureTime(3), "frame": navigationCaptureFrame(321)}
	caller := &selectAndLockDestinationCaller{contacts: []string{"NAVIGATION", "NAVIGATION"}, regions: []navigationSample{visible}}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": target}, caller, &fixtureReporter{},
	)
	if err == nil || !contains(err.Error(), "Navigation OCR and focused row captures disagree on foreground or frame size") || len(caller.controls) != 0 {
		t.Fatalf("controls=%v error=%v", caller.controls, err)
	}
}

func TestEliteSelectAndLockDestinationMatchesSkewedRow(t *testing.T) {
	// The same orange row occupies most of the padded context of two long
	// skewed labels. Their aligned center bands distinguish the actual focus.
	const target = "SHAW STATION"
	const focusY = 562
	row := func(text string, y int) map[string]any {
		const width, height, rise = 260, 20, 32
		const contextWidth, contextHeight = 96, height + rise + 16
		const left = 605
		top := y - rise - 8
		pixels := make([]int, contextWidth*contextHeight)
		for dy := range contextHeight {
			for dx := range contextWidth {
				highlightCenter := focusY + height/2 + (contextWidth-dx)*rise/width
				if yy := top + dy; yy >= highlightCenter-17 && yy <= highlightCenter+17 {
					pixels[dy*contextWidth+dx] = 0xff9000
				}
			}
		}
		return navigationSampleRow(text, left, y, width, height, rise,
			map[string]any{"x": left - contextWidth, "y": top, "w": contextWidth, "h": contextHeight, "pixels": pixels},
		)
	}
	visible := navigationSampleRows(row(target, 460), row("LHS 6050", focusY), row("LHS 6051", focusY+32))
	visible.focus = navigationFocusBand(focusY+20, 103)
	focused := visible
	focused.focus = navigationFocusBand(480, 103)
	locked := navigationRows("< SHAW STATION >", 460, "< SHAW STATION >", 460)
	caller := &selectAndLockDestinationCaller{
		contacts: []string{"NAVIGATION", "NAVIGATION", "ABSENT", "ABSENT"},
		regions:  []navigationSample{visible, visible, focused, focused, locked, locked},
		buttons:  []json.RawMessage{lockDestinationButton("FOCUSED"), lockDestinationButton("FOCUSED")},
		details:  []json.RawMessage{lockDestinationOCR("LOCK DESTINATION"), lockDestinationOCR("LOCK DESTINATION")},
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": target}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !equalStrings(caller.controls, []string{"UP", "SELECT", "SELECT", "FOCUS_LEFT_PANEL"}) || !contains(string(output), `"result":"ACQUIRED"`) {
		t.Fatalf("controls=%v output=%s", caller.controls, output)
	}
}

func TestEliteSelectAndLockDestinationAcceptsStableSingleBracketLockEvidence(t *testing.T) {
	caller := &selectAndLockDestinationCaller{
		contacts: []string{"NAVIGATION", "NAVIGATION", "ABSENT", "ABSENT"},
		regions: []navigationSample{
			navigationRows("LHS 163", 460, "LHS 163", 460), navigationRows("LHS 163", 460, "LHS 163", 460),
			navigationRows("< LHS 163", 460, "< LHS 163", 460), navigationRows("< LHS 163", 460, "< LHS 163", 460),
		},
		buttons: []json.RawMessage{lockDestinationButton("FOCUSED"), lockDestinationButton("FOCUSED")},
		details: []json.RawMessage{lockDestinationOCR("LOCK DESTINATION"), lockDestinationOCR("LOCK DESTINATION")},
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": "LHS 163"}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(string(output), `"result":"ACQUIRED"`) || !contains(string(output), `"bracketEvidence":"LEADING_ONLY"`) {
		t.Fatalf("output=%s", output)
	}
}

func TestEliteSelectAndLockDestinationRecoversWhenCompactHeaderLooksSelected(t *testing.T) {
	emptyRegions := navigationSampleRows()
	caller := &selectAndLockDestinationCaller{
		contacts: []string{
			"CONTACTS", "CONTACTS", // compact forward-view header false positive
			"CONTACTS", "CONTACTS", // NEXT_PANEL was ignored without panel focus
			"NAVIGATION", "NAVIGATION", // FOCUS_LEFT_PANEL opens Navigation
			"CONTACTS", "CONTACTS", // compact header remains after panel closes
		},
		regions: []navigationSample{
			navigationRows("SURAYEV HUB", 460, "SURAYEV HUB", 460), navigationRows("SURAYEV HUB", 460, "SURAYEV HUB", 460),
			navigationRows("< SURAYEV HUB >", 460, "< SURAYEV HUB >", 460), navigationRows("< SURAYEV HUB >", 460, "< SURAYEV HUB >", 460),
			emptyRegions, emptyRegions, emptyRegions, emptyRegions,
		},
		buttons: []json.RawMessage{lockDestinationButton("FOCUSED"), lockDestinationButton("FOCUSED")},
		details: []json.RawMessage{lockDestinationOCR("LOCK DESTINATION"), lockDestinationOCR("LOCK DESTINATION")},
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": "SURAYEV HUB"}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	wantControls := []string{"NEXT_PANEL", "FOCUS_LEFT_PANEL", "SELECT", "SELECT", "FOCUS_LEFT_PANEL"}
	if !equalStrings(caller.controls, wantControls) {
		t.Fatalf("controls=%v want=%v", caller.controls, wantControls)
	}
	if !contains(string(output), `"result":"ACQUIRED"`) || !contains(string(output), `"openedPanel":true`) {
		t.Fatalf("output=%s", output)
	}
}

func TestEliteSelectAndLockDestinationProbesAmbiguousForwardViewBeforeSelecting(t *testing.T) {
	emptyRegions := navigationSampleRows()
	caller := &selectAndLockDestinationCaller{
		contacts: []string{
			"UNKNOWN", "UNKNOWN", "UNKNOWN", "UNKNOWN", // unrelated cockpit pixels conflict at the fixed tab samples
			"NAVIGATION", "NAVIGATION", // the bounded focus probe opens the actual panel
			"ABSENT", "ABSENT",
		},
		regions: []navigationSample{
			emptyRegions, emptyRegions, emptyRegions, emptyRegions,
			navigationRows("SHAW STATION", 460, "SHAW STATION", 460), navigationRows("SHAW STATION", 460, "SHAW STATION", 460),
			navigationRows("< SHAW STATION >", 460, "< SHAW STATION >", 460), navigationRows("< SHAW STATION >", 460, "< SHAW STATION >", 460),
		},
		buttons: []json.RawMessage{lockDestinationButton("FOCUSED"), lockDestinationButton("FOCUSED")},
		details: []json.RawMessage{lockDestinationOCR("LOCK DESTINATION"), lockDestinationOCR("LOCK DESTINATION")},
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": "SHAW STATION"}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	wantControls := []string{"FOCUS_LEFT_PANEL", "SELECT", "SELECT", "FOCUS_LEFT_PANEL"}
	if !equalStrings(caller.controls, wantControls) || !contains(string(output), `"result":"ACQUIRED"`) || !contains(string(output), `"openedPanel":true`) {
		t.Fatalf("controls=%v output=%s", caller.controls, output)
	}
}

func TestEliteSelectAndLockDestinationUsesSecondProbeForAmbiguousOpenPanel(t *testing.T) {
	emptyRegions := navigationSampleRows()
	caller := &selectAndLockDestinationCaller{
		contacts: []string{
			"UNKNOWN", "UNKNOWN", "UNKNOWN", "UNKNOWN", // an open non-Navigation panel cannot be classified
			"UNKNOWN", "UNKNOWN", "UNKNOWN", "UNKNOWN", // first probe closes it into the ambiguous compact HUD
			"CONTACTS", "CONTACTS", // second probe reopens the panel in a known tab
			"NAVIGATION", "NAVIGATION",
			"ABSENT", "ABSENT",
		},
		regions: []navigationSample{
			emptyRegions, emptyRegions, emptyRegions, emptyRegions,
			navigationRows("SHAW STATION", 460, "SHAW STATION", 460), navigationRows("SHAW STATION", 460, "SHAW STATION", 460),
			navigationRows("< SHAW STATION >", 460, "< SHAW STATION >", 460), navigationRows("< SHAW STATION >", 460, "< SHAW STATION >", 460),
		},
		buttons: []json.RawMessage{lockDestinationButton("FOCUSED"), lockDestinationButton("FOCUSED")},
		details: []json.RawMessage{lockDestinationOCR("LOCK DESTINATION"), lockDestinationOCR("LOCK DESTINATION")},
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": "SHAW STATION"}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	wantControls := []string{"FOCUS_LEFT_PANEL", "FOCUS_LEFT_PANEL", "NEXT_PANEL", "SELECT", "SELECT", "FOCUS_LEFT_PANEL"}
	if !equalStrings(caller.controls, wantControls) || !contains(string(output), `"result":"ACQUIRED"`) {
		t.Fatalf("controls=%v output=%s", caller.controls, output)
	}
}

func TestEliteSelectAndLockDestinationAcceptsUniqueExactNameBesideSimilarSystem(t *testing.T) {
	rows := func(targetText string, focusedText string) navigationSample {
		value := navigationRows(targetText, 460, focusedText, 460)
		value.rows = append(value.rows, navigationSampleRow("TASCHETER SECTOR AG-O A6-1", 520, 520, 280, 30, 0,
			map[string]any{"x": 519, "y": 535, "w": 1, "h": 1, "pixels": []int{0}},
		))
		return value
	}
	caller := &selectAndLockDestinationCaller{
		contacts: []string{"NAVIGATION", "NAVIGATION", "ABSENT", "ABSENT"},
		regions: []navigationSample{
			rows("TASCHETER SECTOR BG-O A6-1", "TASCHETER SECTOR BG-O A6-1"), rows("TASCHETER SECTOR BG-O A6-1", "TASCHETER SECTOR BG-O A6-1"),
			navigationRows("< TASCHETER SECTOR BG-O A6-1", 460, "< TASCHETER SECTOR BG-O A6-1", 460), navigationRows("< TASCHETER SECTOR BG-O A6-1", 460, "< TASCHETER SECTOR BG-O A6-1", 460),
		},
		buttons: []json.RawMessage{lockDestinationButton("FOCUSED"), lockDestinationButton("FOCUSED")},
		details: []json.RawMessage{lockDestinationOCR("LOCK DESTINATION"), lockDestinationOCR("LOCK DESTINATION")},
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": "TASCHETER SECTOR BG-O A6-1"}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(string(output), `"result":"ACQUIRED"`) {
		t.Fatalf("output=%s", output)
	}
}

func TestEliteSelectAndLockDestinationWaitsForTwoFreshPairsWhenFocusedNameIsUnreadable(t *testing.T) {
	const target = "NLTT 8662"
	visible := navigationRows(target, 520, target, 520)
	visible.focus = navigationFocusBand(460, 0)
	ambiguous := visible
	ambiguous.focus = map[string]any{"state": "UNKNOWN", "reason": "FOCUSED_ROW_NOT_UNIQUE", "candidateCount": 2, "row": nil}
	focused := navigationRows(target, 520, target, 520)
	locked := navigationRows("< NLTT 8662", 520, "< NLTT 8662", 520)
	caller := &selectAndLockDestinationCaller{
		contacts: []string{"NAVIGATION", "NAVIGATION", "ABSENT", "ABSENT"},
		regions: []navigationSample{
			visible, ambiguous, visible, visible, focused, focused, locked, locked,
		},
		buttons: []json.RawMessage{lockDestinationButton("FOCUSED"), lockDestinationButton("FOCUSED")},
		details: []json.RawMessage{lockDestinationOCR("LOCK DESTINATION"), lockDestinationOCR("LOCK DESTINATION")},
	}
	reporter := &fixtureReporter{}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": target}, caller, reporter,
	)
	if err != nil {
		t.Fatal(err)
	}
	wantControls := []string{"DOWN", "SELECT", "SELECT", "FOCUS_LEFT_PANEL"}
	if !equalStrings(caller.controls, wantControls) || !contains(string(output), `"result":"ACQUIRED"`) {
		t.Fatalf("controls=%v output=%s", caller.controls, output)
	}
	var sawAmbiguity, sawMove bool
	for _, payload := range reporter.payloads {
		event := string(payload)
		if contains(event, `"targetState":"UNKNOWN"`) && contains(event, `"candidateCount":2`) {
			sawAmbiguity = true
		}
		if contains(event, `"phase":"MOVING_FOCUS"`) {
			sawMove = true
			if !sawAmbiguity || !contains(event, `"captureArtifactId":"capture-4"`) {
				t.Fatalf("input preceded two fresh observations after ambiguity: %s", event)
			}
		}
	}
	if !sawMove || caller.focusCalls != 6 {
		t.Fatalf("saw move=%v focus calls=%d, want six focus observations and then bracket-only lock confirmation", sawMove, caller.focusCalls)
	}
}

func TestEliteSelectAndLockDestinationAcceptsBandDespiteAdjacentContextSpill(t *testing.T) {
	caller := &selectAndLockDestinationCaller{
		contacts: []string{"NAVIGATION", "NAVIGATION", "ABSENT", "ABSENT"},
		regions: []navigationSample{
			navigationRowsWithContextFill("NAV BEACON", 520, 6, "OBAMA REACH", 480, 5, 480),
			navigationRowsWithContextFill("NAV BEACON", 520, 6, "OBAMA REACH", 480, 5, 480),
			navigationRowsWithContextFill("NAV BEACON", 520, 5, "OBAMA REACH", 480, 6, 520),
			navigationRowsWithContextFill("NAV BEACON", 520, 5, "OBAMA REACH", 480, 6, 520),
			navigationRows("< NAV BEACON", 520, "< NAV BEACON", 520), navigationRows("< NAV BEACON", 520, "< NAV BEACON", 520),
		},
		buttons: []json.RawMessage{lockDestinationButton("FOCUSED"), lockDestinationButton("FOCUSED")},
		details: []json.RawMessage{lockDestinationOCR("LOCK DESTINATION"), lockDestinationOCR("LOCK DESTINATION")},
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": "NAV BEACON"}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	wantControls := []string{"DOWN", "SELECT", "SELECT", "FOCUS_LEFT_PANEL"}
	if !equalStrings(caller.controls, wantControls) || !contains(string(output), `"result":"ACQUIRED"`) || !contains(string(output), `"reason":"NAVIGATION_DESTINATION_BRACKETS_CONFIRMED"`) {
		t.Fatalf("controls=%v output=%s", caller.controls, output)
	}
}

func TestEliteSelectAndLockDestinationIgnoresBrightRepeatedXPanelControl(t *testing.T) {
	withControl := func() navigationSample {
		base := navigationRows("OBAMA REACH", 520, "< NAV BEACON >", 480)
		pixels := make([]int, 80)
		for index := 0; index < 7; index++ {
			pixels[index*8] = 0xff9000
		}
		base.rows = append(base.rows, navigationSampleRow("XX", 450, 390, 20, 20, 0,
			map[string]any{"x": 370, "y": 400, "w": 80, "h": 1, "pixels": pixels},
		))
		return base
	}
	caller := &selectAndLockDestinationCaller{
		contacts: []string{"NAVIGATION", "NAVIGATION", "ABSENT", "ABSENT"},
		regions: []navigationSample{
			withControl(), withControl(),
			navigationRows("OBAMA REACH", 520, "OBAMA REACH", 520), navigationRows("OBAMA REACH", 520, "OBAMA REACH", 520),
			navigationRows("< OBAMA REACH", 520, "< OBAMA REACH", 520), navigationRows("< OBAMA REACH", 520, "< OBAMA REACH", 520),
		},
		buttons: []json.RawMessage{lockDestinationButton("FOCUSED"), lockDestinationButton("FOCUSED")},
		details: []json.RawMessage{lockDestinationOCR("LOCK DESTINATION"), lockDestinationOCR("LOCK DESTINATION")},
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": "OBAMA REACH"}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	wantControls := []string{"DOWN", "SELECT", "SELECT", "FOCUS_LEFT_PANEL"}
	if !equalStrings(caller.controls, wantControls) || !contains(string(output), `"result":"ACQUIRED"`) {
		t.Fatalf("controls=%v output=%s", caller.controls, output)
	}
}

func TestEliteSelectAndLockDestinationReachesExactTargetOnEighthInputWithinStepBudget(t *testing.T) {
	regions := make([]navigationSample, 0, 20)
	for focusedIndex := 0; focusedIndex <= 8; focusedIndex++ {
		observation := navigationMenuRows("CREON'S STANDING", focusedIndex, false)
		regions = append(regions, observation, observation)
	}
	locked := navigationMenuRows("CREON'S STANDING", 8, true)
	regions = append(regions, locked, locked)
	caller := &selectAndLockDestinationCaller{
		contacts: []string{"NAVIGATION", "NAVIGATION", "ABSENT", "ABSENT"},
		regions:  regions,
		buttons:  []json.RawMessage{lockDestinationButton("FOCUSED"), lockDestinationButton("FOCUSED")},
		details:  []json.RawMessage{lockDestinationOCR("LOCK DESTINATION"), lockDestinationOCR("LOCK DESTINATION")},
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": "CREON'S STANDING"}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	wantControls := []string{"DOWN", "DOWN", "DOWN", "DOWN", "DOWN", "DOWN", "DOWN", "DOWN", "SELECT", "SELECT", "FOCUS_LEFT_PANEL"}
	if !equalStrings(caller.controls, wantControls) || !contains(string(output), `"navigationCount":8`) || !contains(string(output), `"result":"ACQUIRED"`) {
		t.Fatalf("controls=%v output=%s", caller.controls, output)
	}
}

func TestEliteSelectAndLockDestinationFailsWithoutNamedVisibleTarget(t *testing.T) {
	caller := &selectAndLockDestinationCaller{
		contacts: []string{"NAVIGATION", "NAVIGATION"},
		regions: []navigationSample{
			navigationTargetRow("LHS 6050"), navigationTargetRow("LHS 6050"),
			navigationTargetRow("LHS 6050"), navigationTargetRow("LHS 6050"),
		},
	}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": "NAV BEACON"}, caller, &fixtureReporter{},
	)
	if err == nil || !contains(err.Error(), "named Navigation target did not produce two agreeing current observations") {
		t.Fatalf("error=%v", err)
	}
	for _, control := range caller.controls {
		if control == "SELECT" {
			t.Fatalf("missing target triggered SELECT: controls=%v", caller.controls)
		}
	}
}

func TestEliteSelectAndLockDestinationRejectsDifferentNumericIdentity(t *testing.T) {
	caller := &selectAndLockDestinationCaller{
		contacts: []string{"NAVIGATION", "NAVIGATION"},
		regions: []navigationSample{
			navigationTargetRow("23 ARIETIS"), navigationTargetRow("23 ARIETIS"),
			navigationTargetRow("23 ARIETIS"), navigationTargetRow("23 ARIETIS"),
		},
	}
	_, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": "47 ARIETIS"}, caller, &fixtureReporter{},
	)
	if err == nil || !contains(err.Error(), "named Navigation target did not produce two agreeing current observations") {
		t.Fatalf("error=%v", err)
	}
	if len(caller.controls) != 0 {
		t.Fatalf("different numeric identity triggered controls=%v", caller.controls)
	}
}

func TestEliteSelectAndLockDestinationUsesObservedTabStatesToReachNavigation(t *testing.T) {
	caller := &selectAndLockDestinationCaller{
		contacts: []string{
			"CONTACTS", "CONTACTS",
			"SYSTEM", "SYSTEM",
			"NAVIGATION", "NAVIGATION",
			"ABSENT", "ABSENT",
		},
		regions: []navigationSample{navigationRows("< NAV BEACON >", 480, "< NAV BEACON >", 480), navigationRows("< NAV BEACON >", 480, "< NAV BEACON >", 480)},
	}
	output, err := (Runner{Sleep: immediateSleep}).Run(
		context.Background(), loadEliteSelectAndLockDestinationPackage(t), map[string]any{"targetName": "NAV BEACON"}, caller, &fixtureReporter{},
	)
	if err != nil {
		t.Fatal(err)
	}
	wantControls := []string{"NEXT_PANEL", "NEXT_PANEL", "FOCUS_LEFT_PANEL"}
	if !equalStrings(caller.controls, wantControls) {
		t.Fatalf("controls=%v want=%v", caller.controls, wantControls)
	}
	if !contains(string(output), `"result":"EXISTING"`) || !contains(string(output), `"openedPanel":false`) || !contains(string(output), `"restoredView":true`) {
		t.Fatalf("output=%s", output)
	}
}

func equalStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
