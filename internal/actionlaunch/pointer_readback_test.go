package actionlaunch

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

// Both calls use the same device. The cleanup move changes its live
// position, so the final error must already contain the original sample.
type readbackDriver struct {
	pointeraction.Driver
	state windowsinput.PointerState
	moves [][2]int
}

func (d *readbackDriver) Gesture(_ context.Context, g windowsinput.PointerGesture) (windowsinput.PointerEvidence, error) {
	if g.Operation != windowsinput.PointerMoveOperation {
		return windowsinput.PointerEvidence{}, errors.New("unexpected gesture")
	}
	if err := g.CheckForeground(); err != nil {
		return windowsinput.PointerEvidence{}, err
	}
	d.moves = append(d.moves, [2]int{g.X, g.Y})
	before := d.state
	d.state.X, d.state.Y = g.X, g.Y
	if len(d.moves) == 1 {
		d.state.Y--
	}
	return windowsinput.PointerEvidence{Backend: "setcursorpos", ScreenWidth: 800, ScreenHeight: 600, BeforeMove: &before, Observed: &d.state}, nil
}

func TestWheelPackageRequiresInternalExposure(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "manifest.json"), `{"schemaVersion":2,"version":1,"title":"Fixture","operation":"scroll-screen","taskDocument":"TASK.md","inputSchema":"input.schema.json","outputSchema":"output.schema.json"}`)
	writeTestFile(t, filepath.Join(dir, "input.schema.json"), `{"type":"object"}`)
	writeTestFile(t, filepath.Join(dir, "output.schema.json"), `{"type":"object"}`)
	writeTestFile(t, filepath.Join(dir, "TASK.md"), "# Fixture\n")
	action := rules.Action{Root: dir, Exposure: rules.ActionExposurePublic}
	if _, err := loadPointer(action); err == nil || !strings.Contains(err.Error(), "requires internal exposure") {
		t.Fatalf("unexpected public wheel result: %v", err)
	}
	action.Exposure = rules.ActionExposureInternal
	if _, err := loadPointer(action); err != nil {
		t.Fatal(err)
	}
}

func TestNestedMoveReadbackSurvivesCompensation(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "game.exe")
	for _, name := range []string{"parent", "child", "move"} {
		if err := os.MkdirAll(filepath.Join(root, "Actions", name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeTestFile(t, filepath.Join(root, rules.RuleFilename), `{
  "schemaVersion":7,"description":"Readback fixture.","runtimeProfiles":{},
  "actions":{
    "game/parent":{"path":"Actions/parent","runtime":"windows-streaming-action-v1","execution":{"completion":"stream","lifecycle":"linear","interruptible":true},"registrableAs":[]},
    "game/child":{"path":"Actions/child","runtime":"windows-streaming-action-v1","execution":{"completion":"stream","lifecycle":"linear","interruptible":true},"registrableAs":[]},
    "game/move":{"path":"Actions/move","runtime":"windows-pointer-action-v1","execution":{"completion":"return"},"registrableAs":[]}
  },"ephemeralActionSequence":{"allowedActions":[]},"registrations":{}
}`)
	writeTestFile(t, filepath.Join(root, rules.AgentsFilename), "# Fixture\n")
	const object = `{"type":"object"}`
	writeStreamingFixturePackage(t, filepath.Join(root, "Actions", "parent"), `def main(ctx):
    return action.call(id="game/child", inputs={})
`, object, object)
	writeStreamingFixturePackage(t, filepath.Join(root, "Actions", "child"), `def main(ctx):
    action.on_failure(id="game/move", inputs={"x": 15, "y": 20})
    return action.call(id="game/move", inputs={"x": 50, "y": 60})
`, object, object)
	move := filepath.Join(root, "Actions", "move")
	writeTestFile(t, filepath.Join(move, "manifest.json"), `{"schemaVersion":2,"version":1,"title":"Fixture","operation":"move-screen","taskDocument":"TASK.md","inputSchema":"input.schema.json","outputSchema":"output.schema.json"}`)
	writeTestFile(t, filepath.Join(move, "input.schema.json"), `{"type":"object","required":["x","y"],"properties":{"x":{"type":"integer"},"y":{"type":"integer"}}}`)
	writeTestFile(t, filepath.Join(move, "output.schema.json"), object)
	writeTestFile(t, filepath.Join(move, "TASK.md"), "# Fixture\n")
	store, err := rules.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	fg := func() (foreground.Info, error) {
		return foreground.Info{ExecutableName: "game.exe", ProcessID: 7, ExecutablePath: `C:\Apps\game.exe`}, nil
	}
	driver := &readbackDriver{state: windowsinput.PointerState{X: 3, Y: 4}}
	controller, err := pointeraction.NewController(driver, fg)
	if err != nil {
		t.Fatal(err)
	}
	executor, err := New(store, fakeObservationExecutor{}, fakeRegionCapturer{}, &fakeOCRRecognizer{}, fakeInputExecutor{}, controller, fg)
	if err != nil {
		t.Fatal(err)
	}
	rep := &fakeStreamingReporter{}
	_, err = executor.RunStreaming(context.Background(), scriptlaunch.Invocation{Capability: "game/parent", Inputs: map[string]any{}}, rep)
	var cause *windowsinput.Error
	if !errors.As(err, &cause) || cause.Code != "INPUT_POINTER_MOVED" || cause.Stage != "verifying-move-screen" {
		t.Fatalf("nested failure %v", err)
	}
	if len(driver.moves) != 2 || driver.moves[0] != [2]int{50, 60} || driver.moves[1] != [2]int{15, 20} {
		t.Fatalf("unexpected input %v", driver.moves)
	}
	if strings.Join(rep.types, ",") != "action.child.started,action.child.failed" {
		t.Fatalf("events=%v", rep.types)
	}
	var payload struct{ ActionID, ChildExecutionID, Error string }
	if e := json.Unmarshal(rep.payloads[1], &payload); e != nil {
		t.Fatal(e)
	}
	if payload.ActionID != "game/child" || payload.ChildExecutionID == "" || !strings.Contains(err.Error(), payload.Error) || !strings.Contains(payload.Error, "requested=(50,60) before=(3,4) observed=(50,59)") || strings.Contains(payload.Error, "(15,20)") {
		t.Fatalf("lost original failure %s", rep.payloads[1])
	}
}
