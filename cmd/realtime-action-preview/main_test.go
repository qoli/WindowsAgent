package main

import (
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/realtime"
)

func TestPreviewStages(t *testing.T) {
	const input = `{"goal":"open menu","guide":"Read the label.\nClick the button.","condition":"menu visible","reading":"Options","target":"blue button"}`
	for stage, want := range map[realtime.Stage]string{
		realtime.Stability: "Output only READY or WAIT.",
		realtime.Observe:   "Use ONLY this latest screenshot. Read the label.",
		realtime.Decide:    `LATEST SCREEN NOW: "Options"`,
		realtime.Locate:    "Locate the center of blue button in this screenshot.",
	} {
		var out strings.Builder
		err := run(strings.NewReader(input), &out, stage, false, false)
		if err != nil || !strings.Contains(out.String(), want) ||
			strings.Contains(out.String(), "Click the button.") != (stage == realtime.Decide) ||
			strings.Contains(out.String(), "blue button") != (stage == realtime.Locate) {
			t.Fatal(stage, err, out.String())
		}
	}
}
