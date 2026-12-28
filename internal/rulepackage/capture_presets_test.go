package rulepackage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/imagefx"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
)

func TestCapturePresetProjectionWithoutActions(t *testing.T) {
	const id = "Reader.exe"
	dir := filepath.Join(t.TempDir(), id)
	if err := os.MkdirAll(filepath.Join(dir, "Filters"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const profile = "ocr/line"
	const rule = `{"schemaVersion":7,"description":"Private crop viewer","runtimeProfiles":{
  "ocr/line":{"runtime":"ppocr-onnx-dml-worker-v1","residency":"while-rule-active","artifactId":"ppocrv6-small-rec-onnx-official-w480",
  "capturePresets":{"bright":{"recognition":[{"filter":"line.fx","backend":"d3d11"}]}}}},
  "actions":{},"registrations":{},"ephemeralActionSequence":{"allowedActions":[]}}`
	const filter = "Filters/line.fx"
	const script = "int score(int3 c) { return c.r; }"
	write("rule.json", rule)
	write(filter, script)
	write("Filters/unused.fx", "unused")
	c, report, err := Build(dir, id, source)
	if err != nil || !report.Valid || report.ActionCount != 0 || len(c.Files) != 2 || string(c.Files[filter]) != script {
		t.Fatal("invalid crop-only closure", err, report)
	}
	out := t.TempDir()
	if err := WritePayload(filepath.Join(out, id), c.Manifest, c.Files); err != nil {
		t.Fatal(err)
	}
	store, err := rules.New(out)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := store.Pin(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(out, id, filter)); err != nil {
		t.Fatal(err)
	}
	fx, err := snap.CaptureFX(profile, "bright")
	if err != nil || len(fx.Recognition) != 1 || fx.Recognition[0].SourceSHA256 != ruleinventory.Hash(c.Files[filter]) {
		t.Fatal("lost pinned bytes", err)
	}
	for _, v := range [][2]string{{profile, "unknown"}, {profile, "../line.fx"}, {"other", "bright"}} {
		if _, err := snap.CaptureFX(v[0], v[1]); err == nil {
			t.Fatalf("resolved undeclared preset %v", v)
		}
	}
	if err := snap.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := snap.CaptureFX(profile, "bright"); err == nil {
		t.Error("read closed snapshot")
	}
	write(filter, script+"\n")
	newer, _, err := Build(dir, id, source)
	if err != nil || newer.Manifest.Generation == c.Manifest.Generation {
		t.Fatal("filter revision not included in generation", err)
	}
	for _, v := range []string{"", "int score(int3 c){ return unsafe(); }", strings.Repeat(" ", imagefx.MaxSourceBytes+1)} {
		write(filter, v)
		if _, _, err := Build(dir, id, source); err == nil {
			t.Fatal("admitted invalid capture FX source")
		}
	}
	if err := os.Remove(filepath.Join(dir, filter)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Build(dir, id, source); err == nil {
		t.Fatal("admitted missing capture FX file")
	}
	for _, change := range [][2]string{{"bright", "../bad"}, {"recognition", "detection"}, {"line.fx", "../line.fx"}, {"d3d11", "auto"}, {"bright", strings.Repeat("a", 64)}} {
		if _, err := rules.ParseDescriptor([]byte(strings.Replace(rule, change[0], change[1], 1))); err == nil {
			t.Fatal("admitted invalid capture preset", change)
		}
	}
}
