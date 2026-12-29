package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Use already-fetched synthetic tables so the bridge test never dials
// Radar, poe.ninja, the game or the live companion.
func fixtureEngine(dir, league string, rates map[string]float64) *Engine {
	table := &exchangeTable{Fetched: time.Now()}
	table.Core.Primary = "divine"
	for id, n := range rates {
		table.Lines = append(table.Lines, struct {
			ID           string
			PrimaryValue float64
		}{id, n})
	}
	return &Engine{
		templates: sampleIndex,
		Dir:       dir, Config: Settings{OfficialMarket: true, SmartPricing: true, LogItems: true, LogQuotes: true, League: league},
		exchanges: map[string]*exchangeTable{"Currency": table},
		export:    &Export{League: league, Latest: time.Now().Unix()}, fetched: time.Now(),
	}
}

// Opt-in interoperability test for a local fake SFTP channel. Put only
// fixture.json and appraisal.json in a NEW temporary directory. The test's peer handles
// query.json by atomically publishing offer-<id>.json beside it. Inspect
// result.json plus the pending/ journal to verify the selected response.
func TestSmartBridge(t *testing.T) {
	dir := os.Getenv("POE2_SMART_TEST_DIR")
	if dir == "" {
		t.Skip("set POE2_SMART_TEST_DIR for an isolated bridge fixture")
	}
	files, err := os.ReadDir(dir)
	if err != nil || !filepath.IsAbs(dir) || len(files) != 2 || files[0].Name() != "appraisal.json" || files[1].Name() != "fixture.json" || !files[0].Type().IsRegular() || !files[1].Type().IsRegular() {
		t.Fatal("expected private fixture directory containing only fixture.json and appraisal.json")
	}
	var f struct {
		Raw, League string
		Base        Base
		Variant     Variant
		Rates       map[string]float64
		PriceCache  bool
	}
	b, err := boundedRead(filepath.Join(dir, "fixture.json"), 200000)
	if err != nil || json.Unmarshal(b, &f) != nil || f.League == "" {
		t.Fatal("invalid fixture")
	}
	index, err := loadModifierIndex(dir)
	if err != nil {
		t.Fatal(err)
	}
	it, ok := parseWithIndex(f.Raw, index)
	if !ok || !isItemCopy(f.Raw) {
		t.Fatal("invalid synthetic game copy")
	}
	e := fixtureEngine(dir, f.League, f.Rates)
	e.templates = index
	e.Config.PriceCache = f.PriceCache
	e.Bases = Catalog{f.Base}
	e.Variants = []Variant{f.Variant}
	if isWombgift(it) {
		if _, ok := it.wombgiftIdentity(e.Bases); !ok {
			t.Fatal("unverified wombgift fixture")
		}
	} else if isTrial(it) {
		if _, ok := it.trialIdentity(e.Bases); !ok {
			t.Fatal("unverified trial fixture")
		}
	} else if target, ok := e.smartTarget(it); !ok || target.Base == "" {
		t.Fatal("unverified smart lookup fixture")
	}
	e.identifyJewel(&it, strings.Split(f.Raw, "\n"))
	it.itemKey = clipboardKey(f.Raw)
	it.trace = e.beginTrace("clipboard")
	if err := it.trace.copy(f.Raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	it.trace.received(it)
	ctx, cancel := context.WithTimeout(context.Background(), 22*time.Second)
	defer cancel()
	c := e.lookup(ctx, it, func(stage Card) { it.trace.report("interim", stage) })
	it.trace.report("display", c)
	if c.appraisal == nil {
		t.Fatal("no appraisal result")
	}
	out := map[string]any{"checkId": it.trace.check, "planId": c.appraisal.PlanID, "rounds": c.appraisal.Rounds,
		"provider": c.Source, "notice": c.Notice, "price": c.Price, "conditions": c.Detail, "note": c.Note, "reference": c.Reference, "reason": c.appraisal.Reason}
	if c.appraisal.SelectedRequestID != "" {
		out["selectedRequestId"] = c.appraisal.SelectedRequestID
	}
	if c.appraisal.ComparisonOnlyID != "" {
		out["comparisonOnlyRequestId"] = c.appraisal.ComparisonOnlyID
	}
	result, err := json.Marshal(out)
	if err != nil || os.WriteFile(filepath.Join(dir, "result.json"), result, 0600) != nil {
		t.Fatal("cannot write appraisal result")
	}
	t.Logf("rounds=%d selected=%v reason=%s", len(c.appraisal.Rounds), c.appraisal.SelectedRequestID != "", c.appraisal.Reason)
}
