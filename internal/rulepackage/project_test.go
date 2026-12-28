package rulepackage

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/actioncheck"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
)

var source = Source{GitRevision: strings.Repeat("a", 40)}

func TestRepositoryRuntimeProjection(t *testing.T) {
	root, err := filepath.Abs("../../Rules")
	if err != nil {
		t.Fatal(err)
	}
	current, err := actioncheck.Check(root)
	if err != nil || !current.Valid {
		t.Fatal(err, current.Issues)
	}
	out := t.TempDir()
	store, err := rules.New(root)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := store.RuleIDs()
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, id := range ids {
		c, _, err := Build(filepath.Join(root, id), id, source)
		if err != nil {
			t.Fatal(id, err)
		}
		for path := range c.Files {
			if path != "rule.json" && path != EvidenceConfig && path != VisualLogConfig && !strings.HasPrefix(path, "Actions/") && !strings.HasPrefix(path, "Filters/") {
				t.Errorf("leaked %s", path)
			}
			if strings.HasSuffix(path, ".md") {
				t.Errorf("leaked %s", path)
			}
		}
		if err := WritePayload(filepath.Join(out, id), c.Manifest, c.Files); err != nil {
			t.Fatal(err)
		}
		selected, err := rules.New(out)
		if err != nil {
			t.Fatal(err)
		}
		pin, err := selected.Pin(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if pin.Version().Generation != c.Manifest.Generation {
			t.Fatal("snapshot digest differs", id)
		}
		actions, _, err := selected.ReadAllActions(id)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range actions {
			kinds[a.Runtime] = true
			bound, err := pin.Bind(a)
			if err != nil {
				t.Fatal(a.ID, err)
			}
			actual, err := ruleinventory.Scan(context.Background(), bound.Root, false, nil)
			if err != nil || bound.Version.PackageSHA256 != ruleinventory.Digest(actual.Entries) {
				t.Fatal(a.ID, err)
			}
		}
		if err := pin.Close(); err != nil {
			t.Fatal(err)
		}
	}
	projected, err := actioncheck.Check(out)
	if err != nil || !projected.Valid || current.RuleCount != projected.RuleCount || current.ActionCount != projected.ActionCount || current.DependencyCount != projected.DependencyCount || len(kinds) < 9 {
		t.Fatal(err, current, projected, kinds)
	}
}

func fixture(t *testing.T) (string, string) {
	t.Helper()
	const id = "CrimsonDesert.exe"
	dir := filepath.Join(t.TempDir(), id)
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("../../Rules", id))); err != nil {
		t.Fatal(err)
	}
	return dir, id
}

func TestBuildDiffFreezeAndTamper(t *testing.T) {
	dir, id := fixture(t)
	build := func() Candidate {
		t.Helper()
		c, _, err := Build(dir, id, source)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	write := func(name string, data []byte) {
		t.Helper()
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	original := build()
	dest := filepath.Join(t.TempDir(), "frozen")
	if err := original.Write(dest); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"AGENTS.md", "Skills/demo/SKILL.md", "Tools/helper.py", "Tests/sample", "Docs/test", "Actions/inventory/TASK.md"} {
		write(name, []byte("local only"))
	}
	second := build()
	second.Manifest.Source.Dirty = true
	diff, err := Compare(&original.Manifest, second.Manifest)
	if err != nil || !diff.NoOp || diff.TransferBytes != 0 {
		t.Fatal(diff, err)
	}
	const star = "Actions/inventory/main.star"
	write(star, append(slices.Clone(original.Files[star]), []byte("\n# delta\n")...))
	changed := build()
	diff, err = Compare(&original.Manifest, changed.Manifest)
	if err != nil || diff.NoOp || !slices.Equal(diff.Changed, []string{star}) || diff.TransferBytes != int64(len(changed.Files[star])) {
		t.Fatal(diff, err)
	}
	if err = changed.Write(dest); err == nil {
		t.Fatal("overwrote frozen build")
	}
	m, err := ReadManifest(dest)
	if err != nil || m.Generation != original.Manifest.Generation {
		t.Fatal(err)
	}
	if _, err = Verify(filepath.Join(dest, "payload"), m); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dest, "payload", star), []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Verify(filepath.Join(dest, "payload"), m); err == nil {
		t.Fatal("accepted tampering")
	}
	write("Actions/inventory/TASK.md", []byte("  "))
	if _, _, err = Build(dir, id, source); err == nil {
		t.Fatal("accepted empty source contract")
	}
}

func TestRejectMixedLayoutsAndUntrustedManifest(t *testing.T) {
	dir, id := fixture(t)
	c, _, err := Build(dir, id, source)
	if err != nil {
		t.Fatal(err)
	}
	const manifest = "Actions/inventory/manifest.json"
	if bytes.Contains(c.Files[manifest], []byte("taskDocument")) || !bytes.Contains(c.Files[manifest], []byte(`"runtimePackageVersion":1`)) {
		t.Fatal("projection")
	}
	for _, bad := range []string{"missing", "extra", "version", "legacy", "declaration", "runtime"} {
		t.Run(bad, func(t *testing.T) {
			files := make(map[string][]byte)
			for k, v := range c.Files {
				files[k] = v
			}
			switch bad {
			case "missing":
				delete(files, "Actions/inventory/main.star")
			case "extra":
				files["Skills/test/SKILL.md"] = []byte("extra")
			case "version":
				files[manifest] = bytes.Replace(files[manifest], []byte(`"runtimePackageVersion":1`), []byte(`"runtimePackageVersion":99`), 1)
			case "legacy":
				files["rule.json"] = bytes.Replace(files["rule.json"], []byte(`"schemaVersion": 7`), []byte(`"schemaVersion": 6`), 1)
			case "declaration":
				files["rule.json"] = bytes.Replace(files["rule.json"], []byte("{"), []byte(`{"skills":[],`), 1)
			case "runtime":
				files["rule.json"] = bytes.Replace(files["rule.json"], []byte("windows-observation-v1"), []byte("test-unknown"), 1)
			}
			m := c.Manifest
			m.Files, err = ruleinventory.FromFiles(files)
			if err != nil {
				t.Fatal(err)
			}
			m.Generation = ruleinventory.Digest(m.Files)
			dest := filepath.Join(t.TempDir(), "payload")
			if err := WritePayload(dest, m, files); err != nil {
				t.Fatal(err)
			}
			if _, err := Verify(dest, m); err == nil {
				t.Fatal("trusted invalid hashed payload")
			}
		})
	}
	b, _ := json.Marshal(c.Manifest)
	if _, err := ParseManifest(append(b, []byte("{}")...)); err == nil {
		t.Fatal("trailing JSON accepted")
	}
}

func TestObservationConfigurationBelongsToSelectedExecutable(t *testing.T) {
	dir, id := fixture(t)
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	recording := `{"schemaVersion":3,"kind":"evidence-recorder","moduleId":"test/evidence","runtime":"wgc-evidence-video-v1","targetExecutable":"OWNER","recording":{"width":1920,"height":1080,"framesPerSecond":1,"segmentSeconds":10,"codec":"h264","container":"mp4","bitrate":4000000,"includeCursor":false},"frameTap":{"name":"Local\\WindowsAgent.Evidence.Test.v1"},"maxRangeSeconds":3600}`
	visual := `{"schemaVersion":2,"kind":"visual-log","moduleId":"test/visual-log","runtime":"omlx-visual-log-v2","targetExecutable":"OWNER","intervalMs":2000,"warmupCalls":1,"evidence":{"frameTapName":"Local\\WindowsAgent.Evidence.Test.v1","maxFrameAgeMs":3000,"warmupFrameTimeoutMs":5000},"prompt":"Describe this scene.","model":{"id":"test","maxTokens":64,"temperature":1,"topP":0.95,"topK":64},"output":{"stream":"visual-log","observationType":"visual-log.observation","failureType":"visual-log.failure","descriptionMinWords":8,"descriptionMaxWords":16}}`
	visual = strings.ReplaceAll(visual, "OWNER", strings.ToUpper(id))
	write(VisualLogConfig, visual)
	if err := addConfig(dir, id, map[string][]byte{}); err == nil {
		t.Fatal("accepted Visual Log without Evidence")
	}
	write(EvidenceConfig, strings.ReplaceAll(recording, "OWNER", strings.ToLower(id)))
	c, _, err := Build(dir, id, source)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Files[EvidenceConfig]) == 0 || len(c.Files[VisualLogConfig]) == 0 {
		t.Fatal("missing packaged observation configurations")
	}
	for _, invalid := range []string{strings.ReplaceAll(visual, "Test.v1", "Bad.v1"), strings.ReplaceAll(visual, strings.ToUpper(id), "Other.exe")} {
		write(VisualLogConfig, invalid)
		if err := addConfig(dir, id, map[string][]byte{}); err == nil {
			t.Fatal("accepted mismatched Visual Log configuration")
		}
	}
}

func TestEmptyObservationDirectoryIsNotAConfiguration(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"Evidence", "VisualLog"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string][]byte{}
	if err := addConfig(dir, "Game.exe", files); err != nil || len(files) != 0 {
		t.Fatalf("empty observation directories: %v, %v", files, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Evidence", "config.jsn"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := addConfig(dir, "Game.exe", files); err == nil {
		t.Fatal("interpreted a misspelled configuration as removal")
	}
}
