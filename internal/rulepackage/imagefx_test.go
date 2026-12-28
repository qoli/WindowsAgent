package rulepackage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/ocraction"
	"github.com/qoli/WindowsAgent/internal/ocrregionsaction"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
)

func TestFXProjectionAndAdmission(t *testing.T) {
	const id = "OverlayDemo.exe"
	dir := filepath.Join(t.TempDir(), id)
	if err := os.CopyFS(dir, os.DirFS("../../docs/examples/ocr-fx")); err != nil {
		t.Fatal(err)
	}
	write := func(root, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(dir, "Filters/private.fx", "not a referenced filter")
	c, report, err := Build(dir, id, source)
	if err != nil || !report.Valid || report.ActionCount != 2 {
		t.Fatal(err, report)
	}
	if len(c.Files) != 9 || c.Files["Filters/private.fx"] != nil || len(c.Files["Filters/multi.fx"]) == 0 || len(c.Files["Filters/stretch.fx"]) == 0 {
		t.Fatal("incorrect dependency closure", c.Manifest.Files)
	}
	out := t.TempDir()
	payload := filepath.Join(out, id)
	if err := WritePayload(payload, c.Manifest, c.Files); err != nil {
		t.Fatal(err)
	}
	store, err := rules.New(out)
	if err != nil {
		t.Fatal(err)
	}
	actions, _, err := store.ReadAllActions(id)
	if err != nil || len(actions) != 2 {
		t.Fatal(err, actions)
	}
	snap, err := store.Pin(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	if snap.Version().Generation != c.Manifest.Generation {
		t.Fatal("projection and snapshot disagree")
	}
	// The two Actions share a filter. Both must read admitted bytes even
	// when the source disappears before either package is materialized.
	write(payload, "Filters/stretch.fx", "invalid")
	if _, err := Verify(payload, c.Manifest); err == nil {
		t.Fatal("verified mutated filter")
	}
	want := ruleinventory.Hash(c.Files["Filters/stretch.fx"])
	for _, live := range actions {
		bound, err := snap.Bind(live)
		if err != nil {
			t.Fatal(err)
		}
		if bound.RuleRoot == live.RuleRoot {
			t.Fatal("bound to live filter directory")
		}
		switch live.ID {
		case "demo/line":
			cfg, err := ocraction.LoadForRule(bound.Root, bound.RuleRoot)
			if err != nil || cfg.FX == nil || cfg.FX.Recognition[0].SourceSHA256 != want {
				t.Fatal(err, cfg.FX)
			}
		case "demo/labels":
			cfg, err := ocrregionsaction.LoadForRule(bound.Root, bound.RuleRoot)
			if err != nil || cfg.FX == nil || cfg.FX.Recognition[0].SourceSHA256 != want || cfg.FX.Detection[0].Backend != "d3d11" {
				t.Fatal(err, cfg.FX)
			}
		default:
			t.Fatal(live.ID)
		}
	}
	write(dir, "Filters/stretch.fx", "// revision\n"+string(c.Files["Filters/stretch.fx"]))
	next, _, err := Build(dir, id, source)
	if err != nil || next.Manifest.Generation == c.Manifest.Generation {
		t.Fatal("FX revision missing from generation", err)
	}
	write(dir, "Filters/stretch.fx", "int score(int3 c) { return bad(); }")
	if _, _, err := Build(dir, id, source); err == nil || !strings.Contains(err.Error(), "stretch.fx") {
		t.Fatalf("invalid filter: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "Filters", "multi.fx")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Build(dir, id, source); err == nil || !strings.Contains(err.Error(), "multi.fx") {
		t.Fatalf("missing filter: %v", err)
	}
}

func TestFXVerifyRejectsUnreferencedSourceWithMatchingInventory(t *testing.T) {
	const id = "OverlayDemo.exe"
	dir := filepath.Join(t.TempDir(), id)
	if err := os.CopyFS(dir, os.DirFS("../../docs/examples/ocr-fx")); err != nil {
		t.Fatal(err)
	}
	c, _, err := Build(dir, id, source)
	if err != nil {
		t.Fatal(err)
	}
	c.Files["Filters/extra.fx"] = c.Files["Filters/multi.fx"]
	c.Manifest.Files, err = ruleinventory.FromFiles(c.Files)
	if err != nil {
		t.Fatal(err)
	}
	c.Manifest.Generation = ruleinventory.Digest(c.Manifest.Files)
	dst := filepath.Join(t.TempDir(), id)
	if err := WritePayload(dst, c.Manifest, c.Files); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(dst, c.Manifest); err == nil || !strings.Contains(err.Error(), "undeclared members") {
		t.Fatalf("unexpected extra file verdict: %v", err)
	}
}
