package main

import (
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/realtime"
)

func TestPreviewStages(t *testing.T) {
	const input = `{"goal":"open menu","guide":"Read the label.\nClick the button.","condition":"menu visible","reading":"Options","target":"blue button"}`
	for stage, want := range map[realtime.Stage]string{
		realtime.Stability: "Answer with exactly one word: READY or WAIT. No explanation.",
		realtime.Observe:   "Use ONLY this latest screenshot. Read the label.",
		realtime.Decide:    `LATEST SCREEN NOW: "Options"`,
		realtime.Locate:    "Locate the center of blue button in this screenshot.",
	} {
		var out strings.Builder
		err := run(strings.NewReader(input), &out, stage, false, false)
		if err != nil || !strings.Contains(out.String(), want) ||
			strings.Contains(out.String(), "Click the button.") != (stage == realtime.Stability || stage == realtime.Decide) ||
			strings.Contains(out.String(), "blue button") != (stage == realtime.Locate) {
			t.Fatal(stage, err, out.String())
		}
	}
}

func TestStabilityPreviewRequiresSharedGuide(t *testing.T) {
	var out strings.Builder
	err := run(strings.NewReader(`{"goal":"Inspect","condition":"Menu visible"}`), &out, realtime.Stability, false, false)
	if err != realtime.ErrTask || out.Len() != 0 {
		t.Fatal(err, out.String())
	}
}

func TestObservePromptOverride(t *testing.T) {
	const prefix = `{"goal":"Inspect","guide":"Do not click.","condition":"Menu visible","observePrompt":`
	for _, value := range []string{`"Read the label.\nKeep color."`, `""`, `null`, `"  "`} {
		var out strings.Builder
		err := run(strings.NewReader(prefix+value+"}"), &out, realtime.Observe, false, false)
		if value == `"Read the label.\nKeep color."` {
			if err != nil || out.String() != "Goal: Inspect\n\nRead the label.\nKeep color." {
				t.Fatal(err, out.String())
			}
		} else if err != realtime.ErrTask || out.Len() != 0 {
			t.Fatal(value, err, out.String())
		}
	}
}

func TestLocatePreviewWithGuidanceOnly(t *testing.T) {
	for _, value := range []string{`"Use the outline.\nIgnore shadows."`, `""`, `null`, `"  "`} {
		var out strings.Builder
		err := run(strings.NewReader(`{"target":"blue button","locatePrompt":`+value+`}`), &out, realtime.Locate, false, false)
		if value == `"Use the outline.\nIgnore shadows."` {
			if err != nil || !strings.Contains(out.String(), "Use the outline.\nIgnore shadows.") || !strings.Contains(out.String(), "Locate the center of blue button") {
				t.Fatal(err, out.String())
			}
		} else if err != realtime.ErrTask || out.Len() != 0 {
			t.Fatal(value, err, out.String())
		}
	}
}

func TestPreviewEndpoint(t *testing.T) {
	var out strings.Builder
	err := run(strings.NewReader(`{"target":{"tool":"locate-object","object":"left tile","container":"board"}}`), &out, realtime.Locate, false, false)
	if err != nil || !strings.Contains(out.String(), "left tile") || !strings.Contains(out.String(), "locate-object") || strings.Contains(out.String(), "locate-text") {
		t.Fatal(out.String(), err)
	}
}

func TestActPreview(t *testing.T) {
	const task = `{"goal":"open menu","guide":"Read the label.","condition":"menu visible","actPrompt":"Select on screen","reading":"stale","observePrompt":"old read","decidePrompt":"old action"}`
	var out strings.Builder
	err := previewWithTools(strings.NewReader(task), &out, realtime.Act, false, false, "point")
	if err != nil || !strings.Contains(out.String(), "Select on screen") || !strings.Contains(out.String(), `"tool":"point"`) ||
		strings.Contains(out.String(), "old ") || strings.Contains(out.String(), "stale") || strings.Contains(out.String(), "locate-") {
		t.Fatal(err, out.String())
	}
	out.Reset()
	err = run(strings.NewReader(`{"action":"move","target":{"tool":"point","x":0,"y":999}}`), &out, realtime.Act, false, true)
	if err != nil || !strings.Contains(out.String(), `"targetTool":"point"`) {
		t.Fatal(err, out.String())
	}
	for _, v := range []string{`null`, `""`, `" "`} {
		if err := run(strings.NewReader(strings.Replace(task, `"Select on screen"`, v, 1)), &out, realtime.Act, false, false); err == nil {
			t.Fatal(v)
		}
	}
}
