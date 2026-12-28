package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type fakeReply func(map[string]any) map[string]any

func smartFixture(t *testing.T) (*Engine, Item) {
	t.Helper()
	e := fixtureEngine(t.TempDir(), "Sample", map[string]float64{"exalted": .002814, "chaos": .04285, "regal": .002668})
	e.Bases = Catalog{{"綠寶石", "Emerald", "jewel"}}
	it, ok := parseWithIndex(advancedJewel, e.templates)
	if !ok {
		t.Fatal("fixture")
	}
	it.itemKey = clipboardKey(advancedJewel)
	it.trace = e.beginTrace("clipboard")
	return e, it
}

func waitForQuery(t *testing.T, dir, previous string) map[string]any {
	t.Helper()
	timeout := time.Now().Add(6 * time.Second)
	for time.Now().Before(timeout) {
		payload, err := os.ReadFile(filepath.Join(dir, "query.json"))
		var request map[string]any
		if err == nil && json.Unmarshal(payload, &request) == nil && request["id"] != previous {
			id, _ := request["id"].(string)
			if !recordID.MatchString(id) || request["league"] != "Sample" {
				t.Fatal("invalid request identity")
			}
			return request
		}
		time.Sleep(3 * time.Millisecond)
	}
	t.Fatal("missing exchange request")
	return nil
}

// Drive the exact production file transport with isolated, local replies.
// All assertions on the peer and all file publications happen on this test
// goroutine, not on the lookup worker.
func runSmart(t *testing.T, e *Engine, it Item, timeout time.Duration, replies ...fakeReply) (Card, []Card) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	finished := make(chan Card, 1)
	var stages []Card
	it.trace.received(it)
	go func() {
		c := e.lookup(ctx, it, func(stage Card) {
			stages = append(stages, stage)
			it.trace.report("interim", stage)
		})
		it.trace.report("display", c)
		finished <- c
	}()
	id := ""
	for _, respond := range replies {
		q := waitForQuery(t, e.Dir, id)
		id = q["id"].(string)
		data := respond(q)
		data["at"] = time.Now().Unix()
		data["league"] = q["league"]
		if data["id"] == nil {
			data["id"] = id
		}
		raw, err := json.Marshal(data)
		file := filepath.Join(e.Dir, "offer-"+id+".json")
		if err != nil || os.WriteFile(file+".tmp", raw, 0600) != nil || os.Rename(file+".tmp", file) != nil {
			t.Fatal("publish response", err)
		}
	}
	select {
	case c := <-finished:
		for _, path := range []string{"query.json", "query.tmp", "offer-" + id + ".json"} {
			if _, err := os.Stat(filepath.Join(e.Dir, path)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("stale request file", path)
			}
		}
		return c, stages
	case <-time.After(timeout + time.Second):
		t.Fatal("lookup did not return")
		return Card{}, nil
	}
}

func samplePlan(n int) []appraisalStep {
	return []appraisalStep{
		{Detail: "閃電傷害≥12%  暴傷≥14%  印記效果≥8%", Change: "原值", Filters: []Filter{{"x2231156303", 12}, {"x3556824919", 14}, {"x712554801", 8}}},
		{Detail: "閃電傷害≥11%  暴傷≥13%  印記效果≥7%", Change: "微調", Filters: []Filter{{"x2231156303", 11}, {"x3556824919", 13}, {"x712554801", 7}}},
		{Detail: "閃電傷害≥11%  暴傷≥13%", Change: "不限印記", Filters: []Filter{{"x2231156303", 11}, {"x3556824919", 13}}},
	}[:n]
}

func goodPlan(t *testing.T, n int) fakeReply {
	return func(q map[string]any) map[string]any {
		if q["mode"] != "appraise" || q["name"] != nil || q["base"] != "Emerald" || q["source"] != "clipboard" ||
			q["rarity"] != "rare" || q["advanced"] != true || len(q["lines"].([]any)) != 4 {
			t.Fatal("invalid planning payload", q)
		}
		return map[string]any{"plan": samplePlan(n)}
	}
}

func askReply(offers []Offer, total int) map[string]any {
	return map[string]any{"offers": offers, "partial": false, "total": total, "sampledAt": time.Now().Unix()}
}

func readPriceEvents(t *testing.T, e *Engine) []quoteRecord {
	t.Helper()
	dir := filepath.Join(e.Dir, "pending")
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var events []quoteRecord
	for _, file := range files {
		raw, err := os.ReadFile(filepath.Join(dir, file.Name()))
		var row quoteRecord
		if err != nil || json.Unmarshal(raw, &row) != nil {
			t.Fatal("invalid trace")
		}
		if row.Event != "" {
			events = append(events, row)
		}
	}
	return events
}

func TestSmartThreeRoundsAndLedgerSelection(t *testing.T) {
	t.Parallel()
	e, it := smartFixture(t)
	known := map[string]bool{}
	var plan string
	var requests []string
	var previous time.Time
	old := time.Now().Add(-95 * time.Second).Unix()
	check := func(q map[string]any, round int) {
		if q["mode"] != "appraise-round" || len(q) != 6 || q["planId"] != plan || q["round"] != float64(round) ||
			q["filters"] != nil || q["lines"] != nil || known[q["id"].(string)] {
			t.Fatal("round did not reference the authorized plan", q)
		}
		if !previous.IsZero() && time.Since(previous) < roundSpacing-100*time.Millisecond {
			t.Fatal("market rate gate bypassed")
		}
		previous = time.Now()
		known[q["id"].(string)] = true
		requests = append(requests, q["id"].(string))
	}
	c, stages := runSmart(t, e, it, 16*time.Second,
		func(q map[string]any) map[string]any {
			plan = q["id"].(string)
			known[plan] = true
			return goodPlan(t, 3)(q)
		},
		func(q map[string]any) map[string]any {
			check(q, 1)
			offers := sampleOffers("divine", 1, 10, 30, 90, 180)
			offers[3].Extra = true
			return askReply(offers, 88)
		},
		func(q map[string]any) map[string]any {
			check(q, 2)
			reply := askReply(sampleOffers("exalted", 7, 5, 3, 1, 8), 99)
			reply["sampledAt"], reply["reused"] = old, true
			return reply
		},
		func(q map[string]any) map[string]any {
			check(q, 3)
			return askReply(sampleOffers("divine", 30, 50, 60, 70, 90), 100)
		})
	if c.Notice || c.appraisal == nil || c.appraisal.SelectedRequestID != requests[1] || c.Price != "≈ 3–7 E" ||
		c.Detail != samplePlan(3)[1].Detail || c.appraisal.Rounds[1].SampledAt != old || !c.appraisal.Rounds[1].Reused ||
		len(stages) < 4 || !strings.HasPrefix(c.Source, "詞綴比價") {
		t.Fatalf("wrong selection %v", c)
	}
	if stage := stages[len(stages)-1]; stage.appraisal == nil || len(stage.appraisal.Rounds) != 2 || stage.Price != c.Price {
		t.Fatal("third request blanked or changed earlier progress")
	}
	var queries, results, displays int
	for _, row := range readPriceEvents(t, e) {
		d := row.Details
		if row.CheckID != it.trace.check {
			t.Fatal("check identity")
		}
		if row.Event != "display" && d["selectedRequestId"] != nil {
			t.Fatal("progress became a selected response")
		}
		if row.Event == "display" {
			displays++
			if d["selectedRequestId"] != requests[1] || len(d["rounds"].([]any)) != 3 || d["smart"] != true {
				t.Fatal("missing display link")
			}
		}
		if d["provider"] != "official" {
			continue
		}
		i := int(d["attempt"].(float64)) - 1
		if d["smart"] != true || d["requestId"] != requests[i] || d["planId"] != plan {
			t.Fatal("unlinked official attempt")
		}
		if row.Event == "query" {
			queries++
			b, _ := json.Marshal(d["request"])
			var target Request
			if json.Unmarshal(b, &target) != nil || target.ID != requests[i] || !reflect.DeepEqual(target.Filters, samplePlan(3)[i].Filters) || d["conditions"] != samplePlan(3)[i].Detail {
				t.Fatal("missing search parameters")
			}
		}
		if row.Event == "response" {
			results++
			offers := d["offers"].([]any)
			if d["ratesAt"] == nil || d["rates"].(map[string]any)["exalted"] != .002814 {
				t.Fatal("missing conversion")
			}
			if i == 0 && offers[3].(map[string]any)["extra"] != true {
				t.Fatal("lost strong stat flag")
			}
			if i == 1 && (offers[0].(map[string]any)["Amount"] != float64(7) || d["sampledAt"] != float64(old) || d["reused"] != true) {
				t.Fatal("lost order or cache provenance")
			}
		}
	}
	if queries != 3 || results != 3 || displays != 1 {
		t.Fatal(queries, results, displays)
	}
}

func TestSmartStopPreservesEarlierCompleteRound(t *testing.T) {
	for _, code := range []string{"PARTIAL", "LIMIT", "MARKET", "BRIDGE", "TIMEOUT"} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			e, it := smartFixture(t)
			var first string
			replies := []fakeReply{goodPlan(t, 3), func(q map[string]any) map[string]any {
				first = q["id"].(string)
				return askReply(sampleOffers("chaos", 1, 2, 3), 3)
			}}
			budget := 8 * time.Second
			if code == "TIMEOUT" {
				budget = time.Second
			} else {
				replies = append(replies, func(q map[string]any) map[string]any {
					switch code {
					case "PARTIAL":
						return map[string]any{"partial": true, "total": 90, "offers": sampleOffers("divine", 100, 200, 300, 400, 500)}
					case "BRIDGE":
						return map[string]any{"id": "stale", "total": 0, "partial": false, "offers": []Offer{}}
					default:
						return map[string]any{"error": code, "wait": 13}
					}
				})
			}
			c, _ := runSmart(t, e, it, budget, replies...)
			if c.Notice || c.appraisal.Reason != code || c.appraisal.SelectedRequestID != first || len(c.appraisal.Rounds) > 2 || !strings.Contains(c.Note, "保留") || c.Price != "1 C、2 C、3 C" {
				t.Fatal("lost earlier match", code, c)
			}
			if code == "LIMIT" && !strings.Contains(c.appraisal.Rounds[1].Price, "13") {
				t.Fatal("wait missing")
			}
		})
	}
}

func TestSmartCacheGuard(t *testing.T) {
	for _, code := range []string{"NO_MATCH", "NO_OFFERS", "WEIGHTS", "NO_COMPARABLE", "REQUEST", "MATCH"} {
		for _, smart := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s-%t", code, smart), func(t *testing.T) {
				t.Parallel()
				e, it := smartFixture(t)
				e.Config.PriceCache = true
				provider := "同類掛價"
				if smart {
					provider = "詞綴比價"
				}
				responses := []fakeReply{func(q map[string]any) map[string]any {
					if q["mode"] != "cache" || q["itemKey"] != it.itemKey {
						t.Fatal("cache not first")
					}
					return map[string]any{"cache": cachedPrice{Hit: true, Price: "123 E", Title: "舊樣本", CheckID: strings.Repeat("c", 32), Provider: provider, DisplayAt: time.Now().Add(-15 * time.Minute).Format(time.RFC3339Nano)}}
				}}
				switch code {
				case "NO_MATCH", "WEIGHTS", "REQUEST":
					responses = append(responses, func(q map[string]any) map[string]any {
						if q["mode"] != "appraise" {
							t.Fatal("unexpected legacy market lookup")
						}
						return map[string]any{"error": code}
					})
				default:
					responses = append(responses, goodPlan(t, 1), func(q map[string]any) map[string]any {
						if code == "NO_OFFERS" {
							return askReply([]Offer{}, 0)
						}
						o := sampleOffers("divine", 9)
						o[0].Extra = code == "NO_COMPARABLE"
						return askReply(o, 1)
					})
				}
				c, stages := runSmart(t, e, it, 4*time.Second, responses...)
				if len(stages) < 2 || stages[0].Price != "123 E" || strings.Contains(stages[0].Source, "舊版") == smart {
					t.Fatal("cache labelling", stages)
				}
				if code == "MATCH" {
					if c.Notice || c.Price != "9 神聖石" || c.CachedFrom != "" || c.appraisal.SelectedRequestID == "" {
						t.Fatal(c)
					}
					return
				}
				if !c.Notice || c.appraisal.Reason != code || c.appraisal.SelectedRequestID != "" {
					t.Fatal("improper estimate", c)
				}
				show := smart || code == "WEIGHTS" || code == "REQUEST"
				if strings.Contains(c.Reference, "123 E") != show || c.Price == "123 E" {
					t.Fatal("unverified stale price", c)
				}
			})
		}
	}
}
