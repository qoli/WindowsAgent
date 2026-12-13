package poe2market

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/poe2profile"
)

type transport func(*http.Request) (*http.Response, error)

func (fn transport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func reply(code int, data string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(data))}
}

func fixture(t *testing.T, fn func(*http.Request) *http.Response) http.Handler {
	t.Helper()
	srv, err := poe2profile.New(newSkill(transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "www.pathofexile.com" || r.URL.User != nil ||
			r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Accept") != "application/json" ||
			r.Header.Get("User-Agent") == "" {
			t.Fatalf("unexpected request %v", r)
		}
		return fn(r), nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func invoke(t *testing.T, srv http.Handler, op, input string, status int) obj {
	t.Helper()
	req := httptest.NewRequest("POST", "/v1/skills/poe2.market/versions/1.0.0/operations/"+op, strings.NewReader(input))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	var msg struct {
		RequestID, SkillID, Version string
		Result, Error               obj
	}
	if w.Code != status || json.Unmarshal(w.Body.Bytes(), &msg) != nil || msg.RequestID == "" || msg.SkillID != "poe2.market" || msg.Version != "1.0.0" ||
		strings.Contains(w.Body.String(), "DO_NOT_RETURN") {
		t.Fatalf("%s: HTTP %d %s", op, w.Code, w.Body.String())
	}
	if status != 200 {
		return msg.Error
	}
	if msg.Result["source"] != "ggg.trade2" || msg.Result["realm"] != "poe2" || msg.Result["fetchedAt"] == nil {
		t.Fatalf("missing provenance: %v", msg.Result)
	}
	return msg.Result
}

var idA = strings.Repeat("a", 64)
var idB = strings.Repeat("b", 64)
var idC = strings.Repeat("c", 64)

const simple = `{"league":"Test League","category":"weapon.bow"}`

func hits(ids ...string) string {
	b, _ := json.Marshal(obj{"id": "TEST_id-1", "result": ids, "total": len(ids)})
	return string(b)
}

func row(id string) string {
	return `{"id":"` + id + `","listing":{"indexed":"2026-01-01T12:00:00Z","account":{"name":"DO_NOT_RETURN"},"stash":"DO_NOT_RETURN","whisper":"DO_NOT_RETURN","hideout_token":"DO_NOT_RETURN","price":{"type":"~b/o","currency":"exalted","amount":1},"fee":252},"item":{"id":"` + id + `","league":"Test League","realm":"poe2","typeLine":"Test Bow","note":"DO_NOT_RETURN","extended":{"dps":49,"pdps":30,"text":"DO_NOT_RETURN"},"properties":[{"name":"Damage","values":[["10-20",1]]}],"requirements":[{"name":"Level","values":[["14",0]]}],"explicitMods":[{"description":"Added damage","extra":"DO_NOT_RETURN"}],"runeMods":["Test rune"],"sockets":[{"group":0,"type":"rune"}]}}`
}

func TestSearchAndFetch(t *testing.T) {
	const input = `{"league":"Test League","category":"weapon.bow","rarity":"rare","requirements":{"lvl":{"max":18}},"equipment":{"dps":{"min":32}},"misc":{"identified":true,"corrupted":false},"ilvl":{"min":4},"stats":[{"id":"pseudo.pseudo_total_life","min":20},{"id":"explicit.stat_1|1"}],"price":{"currency":"exalted","max":2},"fee":{"max":4000},"indexed":"3days","limit":2}`
	const expected = `{
      "query":{"status":{"option":"securable"},
        "stats":[{"type":"and","filters":[{"id":"pseudo.pseudo_total_life","value":{"min":20}},{"id":"explicit.stat_1|1"}]}],
        "filters":{
          "type_filters":{"filters":{"category":{"option":"weapon.bow"},"rarity":{"option":"rare"},"ilvl":{"min":4}}},
          "equipment_filters":{"filters":{"dps":{"min":32}}},
          "req_filters":{"filters":{"lvl":{"max":18}}},
          "misc_filters":{"filters":{"identified":{"option":"true"},"corrupted":{"option":"false"}}},
          "trade_filters":{"filters":{"price":{"option":"exalted","max":2},"fee":{"max":4000},"indexed":{"option":"3days"}}}
        }},"sort":{"price":"asc"}}`
	count := 0
	s := fixture(t, func(r *http.Request) *http.Response {
		count++
		switch count {
		case 1:
			if r.Method != "POST" || r.URL.RequestURI() != "/api/trade2/search/poe2/Test%20League" || r.Header.Get("Content-Type") != "application/json" {
				t.Fatal(r)
			}
			var got, want obj
			if json.NewDecoder(r.Body).Decode(&got) != nil || json.Unmarshal([]byte(expected), &want) != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("unexpected query %v", got)
			}
			return reply(200, hits(idA, idB, idC))
		case 2:
			if r.Method != "GET" || r.URL.RequestURI() != "/api/trade2/fetch/"+idA+","+idB+"?query=TEST_id-1&realm=poe2" {
				t.Fatal(r)
			}
			return reply(200, `{"result":[`+row(idB)+","+row(idA)+`]}`)
		default:
			t.Fatal("unexpected extra request")
			return nil
		}
	})
	o := invoke(t, s, "search", input, 200)
	if count != 2 || o["searchUrl"] != tradeOrigin+"/trade2/search/poe2/Test%20League/TEST_id-1" || o["total"] != 3.0 || o["requested"] != 2.0 || o["returned"] != 2.0 || o["coverage"] != "complete" {
		t.Fatal(o)
	}
	a := o["listings"].([]any)[0].(obj)
	it := a["item"].(obj)
	if a["id"] != idA || a["rank"] != 1.0 || a["price"].(obj)["amount"] != 1.0 || a["fee"] != 252.0 || it["extended"].(obj)["dps"] != 49.0 ||
		it["runeMods"].([]any)[0] != "Test rune" || it["explicitMods"].([]any)[0] != "Added damage" || it["requirements"] == nil {
		t.Fatal(a)
	}
}

func TestGemAndVanishedListings(t *testing.T) {
	s := fixture(t, func(r *http.Request) *http.Response {
		if r.Method == "POST" {
			raw, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(raw), `"type":"Sample I"`) {
				t.Fatal(string(raw))
			}
			return reply(200, hits(idA, idB, idC))
		}
		return reply(200, `{"result":[null,{"id":"`+idB+`","listing":{"indexed":"2026-01-01T12:00:00Z"},"item":{"id":"`+idB+`","league":"Test League","realm":"poe2","typeLine":"Sample I","support":true,"extended":[],"supportGemRequirements":[{"name":"Dex","values":[["5",0]]}]}}]}`)
	})
	o := invoke(t, s, "search", `{"league":"Test League","type":"Sample I"}`, 200)
	b := o["listings"].([]any)[0].(obj)
	if o["coverage"] != "partial" || o["returned"] != 1.0 || !reflect.DeepEqual(o["missingIds"], []any{idA, idC}) || b["rank"] != 2.0 ||
		b["price"] != nil || b["fee"] != nil || b["item"].(obj)["supportGemRequirements"] == nil {
		t.Fatal(o)
	}
}

func TestZeroSkipsFetch(t *testing.T) {
	s := fixture(t, func(r *http.Request) *http.Response {
		if r.Method != "POST" {
			t.Fatal("fetch on empty search")
		}
		return reply(200, `{"id":"empty","total":0,"result":[]}`)
	})
	o := invoke(t, s, "search", simple, 200)
	if o["total"] != 0.0 || o["returned"] != 0.0 || o["coverage"] != "complete" || len(o["listings"].([]any)) != 0 {
		t.Fatal(o)
	}
}

func TestClosedInputsBeforeNetwork(t *testing.T) {
	s := fixture(t, func(r *http.Request) *http.Response { t.Fatalf("invalid input sent: %v", r); return nil })
	for _, raw := range []string{
		`{}`, `{"category":"weapon.bow"}`, `{"league":"Test"}`, `{"league":"../Test","type":"X"}`,
		`{"league":"X%2f","type":"X"}`, `{"league":"..","type":"X"}`, `{"league":"X","name":"  "}`,
		`{"league":"X","term":"*","type":"X"}`, `{"league":"X","category":"X","disc":"legacy"}`,
		`{"league":"X","type":"X","limit":11}`, `{"league":"X","type":"X","price":{"max":2}}`,
		`{"league":"X","category":"armour","equipment":{"es":{"min":50,"max":10}}}`,
		`{"league":"X","stats":[{"id":"explicit.stat_1","min":5,"max":-1}]}`,
		`{"league":"X","type":"X","fee":{"max":-1}}`, `{"league":"X","type":"X","price":{"currency":"exalted","min":2,"max":1}}`,
		`{"league":"X","stats":[]}`, `{"league":"X","type":"X","requirements":{"lvl":{}}}`,
		`{"league":"X","type":"X","filters":{}}`, `{"league":"X","type":"X","cookie":"X"}`,
		`{"league":"X","type":"X","url":"https://example.invalid"}`, `{"league":"X","type":"A","type":"B"}`,
	} {
		if err := invoke(t, s, "search", raw, 400); err["code"] != "INVALID_INPUT" {
			t.Fatalf("accepted %q", raw)
		}
	}
	invoke(t, s, "find-items", `{"text":" "}`, 400)
	invoke(t, s, "find-stats", `{"text":"test","limit":31}`, 400)
	invoke(t, s, "list-leagues", `{"headers":{}}`, 400)
}

func TestCanceledTransportDoesNotLeak(t *testing.T) {
	p := &provider{client: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) { return nil, context.Canceled })}}
	_, f := p.leagues(context.Background(), nil)
	if f == nil || f.Code != "MARKET_CANCELED" {
		t.Fatal(f)
	}
}
