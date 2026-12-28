package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestProjectHistory is the offline front end for research/replay.py. Reuse
// the actual clipboard parser, dictionary and eligibility checks. The private
// staging directory contains no bridge settings or connection details.
func TestProjectHistory(t *testing.T) {
	dir := os.Getenv("POE2_REPLAY_DIR")
	if dir == "" {
		t.Skip("opt in with research/replay.py")
	}
	if !filepath.IsAbs(dir) {
		t.Fatal("expected absolute replay directory")
	}
	index, err := loadModifierIndex(dir)
	if err != nil {
		t.Fatal(err)
	}
	e := fixtureEngine(dir, "replay", nil)
	for name, dst := range map[string]any{"bases.json": &e.Bases, "variants.json": &e.Variants} {
		b, err := boundedRead(filepath.Join(dir, name), 8<<20)
		if err != nil || json.Unmarshal(b, dst) != nil {
			t.Fatal("missing replay index", name)
		}
	}
	f, err := os.Open(filepath.Join(dir, "copies.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out, err := os.OpenFile(filepath.Join(dir, "projections.ndjson"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	write := json.NewEncoder(out)
	input := bufio.NewScanner(f)
	input.Buffer(make([]byte, 4096), 1<<20)
	for input.Scan() {
		var record struct{ Key, Raw string }
		if err := json.Unmarshal(input.Bytes(), &record); err != nil {
			t.Fatal("invalid replay row")
		}
		it, parsed := parseWithIndex(record.Raw, index)
		target, eligible := e.smartTarget(it)
		if !parsed || !eligible || target.Base == "" || it.affixes == nil || it.missingSource ||
			(it.Rarity == "unique" && !it.Advanced && !hasRollRanges(it.affixes)) {
			continue
		}
		q := planningInput(it, target)
		if err := write.Encode(map[string]any{"key": record.Key, "request": q}); err != nil {
			t.Fatal(err)
		}
	}
	if err := input.Err(); err != nil {
		t.Fatal(err)
	}
}
