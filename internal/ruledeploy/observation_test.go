package ruledeploy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/evidence"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rulepackage"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/visuallog"
)

const testRecording = `{
	"schemaVersion":3, "moduleId":"test/evidence", "kind":"evidence-recorder",
	"runtime":"wgc-evidence-video-v1", "targetExecutable":"Game.exe",
	"recording":{"width":1920,"height":1080,"framesPerSecond":1,"segmentSeconds":10,
		"codec":"h264","container":"mp4","bitrate":4000000,"includeCursor":false},
	"frameTap":{"name":"Local\\WindowsAgent.Evidence.Test.v1"}, "maxRangeSeconds":3600
}`

const testVisual = `{
	"schemaVersion":2, "moduleId":"test/visual-log", "kind":"visual-log",
	"runtime":"omlx-visual-log-v2", "targetExecutable":"Game.exe",
	"intervalMs":2000, "warmupCalls":1, "prompt":"Describe the scene.",
	"evidence":{"frameTapName":"Local\\WindowsAgent.Evidence.Test.v1",
		"maxFrameAgeMs":3000,"warmupFrameTimeoutMs":5000},
	"model":{"id":"test","maxTokens":64,"temperature":1,"topP":0.95,"topK":64},
	"output":{"stream":"visual-log","observationType":"visual-log.observation",
		"failureType":"visual-log.failure","descriptionMinWords":8,"descriptionMaxWords":16}
}`

func observationCandidate(t *testing.T, recording, visual string) rulepackage.Candidate {
	t.Helper()
	c := testCandidate(t, "Game.exe", "game", "")
	if recording != "" {
		c.Files[rulepackage.EvidenceConfig] = []byte(recording)
	}
	if visual != "" {
		c.Files[rulepackage.VisualLogConfig] = []byte(visual)
	}
	entries, err := ruleinventory.FromFiles(c.Files)
	must(t, err)
	c.Manifest.Files = entries
	c.Manifest.Generation = ruleinventory.Digest(entries)
	return c
}

func TestObservationHotUpdate(t *testing.T) {
	e := testEngine(t)
	e.Prerequisites = e.CheckPrerequisites
	plain := observationCandidate(t, "", "")
	publish(t, e, plain)
	store, err := rules.OpenInstalled(e.root)
	must(t, err)

	first := publish(t, e, observationCandidate(t, testRecording, testVisual))
	held, err := store.View()
	must(t, err)

	// Resolve the active index as the observation processes do at startup.
	configPath := func(kind string) string {
		t.Helper()
		dir, _, err := rules.ResolveConfig(filepath.Join(e.root, rules.ActiveFile), "GAME.EXE", kind)
		must(t, err)
		return filepath.Join(dir, kind, "config.json")
	}
	oldFile := configPath("VisualLog")
	oldRecording, err := evidence.LoadConfig(configPath("Evidence"))
	must(t, err)
	second := publish(t, e, observationCandidate(t,
		strings.Replace(testRecording, "3600", "600", 1),
		strings.Replace(testVisual, "Describe the scene.", "Describe the window.", 1)))

	checkMatch := func(view *rules.Store, want string) {
		t.Helper()
		match, err := view.Resolve("game.exe")
		must(t, err)
		dir, _, err := view.ObservationDirectory("game.exe")
		must(t, err)
		if match.Generation != want || filepath.Base(dir) != want {
			t.Fatalf("match=%s directory=%s want=%s", match.Generation, dir, want)
		}
	}
	checkMatch(held, first.Generation)
	checkMatch(store, second.Generation)
	old, err := visuallog.LoadConfig(oldFile)
	must(t, err)
	current, err := visuallog.LoadConfig(configPath("VisualLog"))
	must(t, err)
	rec, err := evidence.LoadConfig(configPath("Evidence"))
	must(t, err)
	if old.Prompt != "Describe the scene." || current.Prompt != "Describe the window." || oldRecording.MaxRangeSeconds != 3600 || rec.MaxRangeSeconds != 600 {
		t.Fatal("unexpected generation selection")
	}

	// A removal-only delta has no transferred files. The old generation
	// remains available for rollback, never as a fallback for a new lookup.
	removed := publish(t, e, plain)
	for _, kind := range []string{"Evidence", "VisualLog"} {
		if _, err := os.Stat(configPath(kind)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s after removal: %v", kind, err)
		}
	}
	tx, err := ID()
	must(t, err)
	restored, err := e.Apply(Plan{
		RuleID: first.RuleID, DeploymentID: tx, Base: Identity(removed.Entry()),
		RollbackOf: first.DeploymentID, ManifestSHA256: first.ManifestSHA256,
	})
	must(t, err)
	if restored.State != Verified || restored.Restarted || restored.Generation != first.Generation || configPath("VisualLog") != oldFile {
		t.Fatalf("rollback: %+v", restored)
	}
}

func TestObservationHotUpdateIndependentChanges(t *testing.T) {
	e := testEngine(t)
	publish(t, e, observationCandidate(t, "", ""))
	// Evidence can stand alone. A prompt-only update must reuse the
	// verified Evidence file, and Visual Log can be removed independently.
	standalone := observationCandidate(t, testRecording, "")
	publish(t, e, standalone)
	publish(t, e, observationCandidate(t, testRecording, testVisual))
	publish(t, e, observationCandidate(t, testRecording, strings.Replace(testVisual, "scene", "window", 1)))
	publish(t, e, standalone)
}

func TestObservationHotUpdateRejectsInvalidPair(t *testing.T) {
	e := testEngine(t)
	first := publish(t, e, observationCandidate(t, testRecording, testVisual))
	for _, candidate := range []rulepackage.Candidate{
		observationCandidate(t, "", testVisual),
		observationCandidate(t, testRecording, strings.Replace(testVisual, "Test.v1", "Other.v1", 1)),
		observationCandidate(t, strings.Replace(testRecording, "Game.exe", "Other.exe", 1), testVisual),
		observationCandidate(t, testRecording, "{"),
	} {
		r, err := e.Apply(stage(t, e, candidate))
		if err == nil || errors.Is(err, ErrPrerequisite) || r.State != Failed {
			t.Fatalf("unexpected validation outcome: %+v %v", r, err)
		}
		must(t, e.Verify(first.RuleID, Identity(first.Entry())))
	}
}
