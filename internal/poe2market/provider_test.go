package poe2market

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDiscovery(t *testing.T) {
	s := fixture(t, func(r *http.Request) *http.Response {
		if r.Method != "GET" || r.URL.RawQuery != "" {
			t.Fatal(r)
		}
		switch r.URL.Path {
		case "/api/trade2/data/leagues":
			return reply(200, `{"result":[{"id":"test","realm":"poe2","text":"Test"},{"id":"other","realm":"pc","text":"Other"}]}`)
		case "/api/trade2/data/items":
			return reply(200, `{"result":[{"id":"gem","entries":[{"type":"Gem I"},{"type":"Gem II"}]},{"id":"accessory","entries":[{"type":"Mock Ring","name":"Gem","text":"Gem Mock Ring","disc":"legacy","flags":{"unique":true},"foo":"DO_NOT_RETURN"}]}]}`)
		case "/api/trade2/data/stats":
			return reply(200, `{"result":[{"id":"pseudo","entries":[{"id":"pseudo.stat_1|2","text":"+#% resistance","extra":"DO_NOT_RETURN"}]}]}`)
		case "/api/trade2/data/filters":
			return reply(200, `{"result":[
              {"id":"type_filters","filters":[{"id":"category","option":{"options":[{"id":null,"text":"Any"},{"id":"gem","text":"Gem"}]}},{"id":"rarity","option":{"options":[{"id":"rare","text":"Rare"}]}}]},
              {"id":"status_filters","filters":[{"id":"status","option":{"options":[{"id":"any","text":"Any"}]}}]},
              {"id":"trade_filters","filters":[{"id":"account","text":"DO_NOT_RETURN"},{"id":"price","option":{"options":[{"id":"exalted","text":"Exalted"}]}},{"id":"indexed","option":{"options":[{"id":"1day","text":"One day"}]}}]}]}`)
		default:
			t.Fatal(r)
			return nil
		}
	})
	if o := invoke(t, s, "list-leagues", "{}", 200); len(o["leagues"].([]any)) != 1 {
		t.Fatal(o)
	}
	o := invoke(t, s, "find-items", `{"text":"gEm","limit":1,"group":"gem"}`, 200)
	if o["total"] != 2.0 || len(o["matches"].([]any)) != 1 || len(o["groups"].([]any)) != 2 {
		t.Fatal(o)
	}
	unique := invoke(t, s, "find-items", `{"text":"mock ring"}`, 200)["matches"].([]any)[0].(obj)
	if unique["unique"] != true || unique["disc"] != "legacy" || unique["type"] != "Mock Ring" || unique["name"] != "Gem" {
		t.Fatal(unique)
	}
	for _, text := range []string{"ReSiSt", "pseudo.stat_1|2"} {
		o = invoke(t, s, "find-stats", `{"text":"`+text+`"}`, 200)
		if o["matches"].([]any)[0].(obj)["id"] != "pseudo.stat_1|2" {
			t.Fatal(o)
		}
	}
	o = invoke(t, s, "get-filters", "{}", 200)
	if len(o["category"].([]any)) != 1 || o["price"].([]any)[0].(obj)["id"] != "exalted" {
		t.Fatal(o)
	}
}

func TestUpstreamFailures(t *testing.T) {
	var code int
	var data string
	calls := 0
	s := fixture(t, func(r *http.Request) *http.Response {
		calls++
		res := reply(code, data)
		res.Header.Set("Location", "https://example.invalid/DO_NOT_RETURN")
		return res
	})
	for _, tc := range []struct {
		upstream, local int
		want            string
	}{
		{400, 400, "MARKET_QUERY_REJECTED"}, {403, 502, "MARKET_ACCESS_DENIED"}, {302, 502, "MARKET_HTTP_ERROR"}, {503, 502, "MARKET_HTTP_ERROR"},
	} {
		calls, code, data = 0, tc.upstream, "DO_NOT_RETURN"
		if e := invoke(t, s, "search", simple, tc.local); e["code"] != tc.want || calls != 1 {
			t.Fatal(e, calls)
		}
	}
	code = 200
	for _, data = range []string{
		"{}", `{"result":[],"id":"x","total":1}`, `{"result":[],"id":"../","total":0}`,
		`{"result":[],"id":"x"}`, `{"result":null,"id":"x","total":0}`,
		`{"id":"x","total":0,"result":[],"total":0}`, hits("../"), hits(idA, idA), strings.Repeat(" ", maxBody+1),
	} {
		calls = 0
		if e := invoke(t, s, "search", simple, 502); e["code"] != "MARKET_INVALID_RESPONSE" || calls != 1 {
			t.Fatal(e, calls)
		}
	}
	data = `{"result":[]}`
	for _, op := range []string{"get-filters", "list-leagues"} {
		invoke(t, s, op, "{}", 502)
	}
	for _, op := range []string{"find-items", "find-stats"} {
		invoke(t, s, op, `{"text":"x"}`, 502)
	}
}

func TestFetchIdentity(t *testing.T) {
	var data string
	s := fixture(t, func(r *http.Request) *http.Response {
		if r.Method == "POST" {
			return reply(200, hits(idA, idB))
		}
		return reply(200, data)
	})
	for _, bad := range []string{
		row(idC), row(idB) + "," + row(idB), strings.Replace(row(idA), idA, idB, 1),
		strings.Replace(row(idA), "Test League", "Other", 1), strings.Replace(row(idA), "poe2", "pc", 1),
		strings.Replace(row(idA), "Test Bow", "", 1), strings.Replace(row(idA), "2026-01-01", "bad", 1),
		strings.Replace(row(idA), `"description"`, `"unknown"`, 1),
	} {
		data = `{"result":[` + bad + `]}`
		if e := invoke(t, s, "search", simple, 502); e["code"] != "MARKET_INVALID_RESPONSE" {
			t.Fatal(e)
		}
	}
	data = `{"result":null}`
	invoke(t, s, "search", simple, 502)
}

func TestRateLimits(t *testing.T) {
	for _, limited := range []string{"search", "fetch", "data"} {
		t.Run(limited, func(t *testing.T) {
			calls := 0
			s := fixture(t, func(r *http.Request) *http.Response {
				calls++
				if limited == "fetch" && r.Method == "POST" {
					return reply(200, hits(idA))
				}
				res := reply(429, "DO_NOT_RETURN")
				res.Header.Set("Retry-After", "23")
				return res
			})
			op, in, requests := "search", simple, 1
			if limited == "data" {
				op, in = "list-leagues", "{}"
			}
			if limited == "fetch" {
				requests = 2
			}
			for i := 0; i < 2; i++ {
				e := invoke(t, s, op, in, 429)
				if e["code"] != "MARKET_RATE_LIMITED" || e["retryAfterSeconds"] != 23.0 || calls != requests {
					t.Fatal(e, calls)
				}
			}
		})
	}
}

func TestWindowExhaustionAllowsOnlyCurrentFetch(t *testing.T) {
	calls := 0
	s := fixture(t, func(r *http.Request) *http.Response {
		calls++
		if r.Method == "GET" {
			return reply(200, `{"result":[`+row(idA)+`]}`)
		}
		res := reply(200, hits(idA))
		res.Header.Set("X-Rate-Limit-Rules", "Ip")
		res.Header.Set("X-Rate-Limit-Ip", "5:10:30,15:60:300")
		res.Header.Set("X-Rate-Limit-Ip-State", "5:10:0,9:60:0")
		return res
	})
	invoke(t, s, "search", simple, 200)
	if e := invoke(t, s, "search", simple, 429); e["retryAfterSeconds"] != 10.0 || calls != 2 {
		t.Fatal(e, calls)
	}
}

func TestBusyAndOffline(t *testing.T) {
	p := &provider{}
	p.mu.Lock()
	_, e := p.bounded(nil)(context.Background(), nil)
	p.mu.Unlock()
	if e.Code != "MARKET_BUSY" || e.RetryAfter != 1 {
		t.Fatal(e)
	}
	p.client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) { return nil, context.DeadlineExceeded })}
	if _, f := p.leagues(context.Background(), nil); f.Code != "MARKET_TIMEOUT" {
		t.Fatal(f)
	}
	p.blocked = map[string]time.Time{}
	res := reply(429, "")
	res.Header.Set("Retry-After", time.Now().UTC().Add(time.Minute).Format(http.TimeFormat))
	p.observeLimits("data", res)
	if f := p.cooldown("data"); f == nil || f.RetryAfter < 59 || f.RetryAfter > 61 {
		t.Fatal(f)
	}
}
