package poe2profile

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"
)

func expiring(fn transport) *provider {
	return &provider{client: &http.Client{Transport: fn}, app: "test", token: "old", refresh: "first", subject: "one", binding: "a", expires: time.Now().Add(15 * time.Second), roster: map[string]character{"ref": {ID: "test"}}}
}

func TestRefreshSerializesAndPreservesIdentity(t *testing.T) {
	exchanges := 0
	p := expiring(func(r *http.Request) *http.Response {
		if r.URL.String() == tokenEndpoint {
			exchanges++
			if r.Method != "POST" || r.Header.Get("Authorization") != "" || r.FormValue("client_id") != "test" || r.FormValue("refresh_token") != "first" || r.FormValue("grant_type") != "refresh_token" || r.FormValue("client_secret") != "" {
				t.Error("invalid refresh request")
			}
			return response(200, `{"access_token":"new","refresh_token":"second","scope":"account:characters","sub":"one","expires_in":3600}`)
		}
		if r.Header.Get("Authorization") != "Bearer new" {
			t.Error("stale access")
		}
		return response(200, `{"characters":[{`+example+`}]}`)
	})
	var group sync.WaitGroup
	for i := 0; i < 4; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			result, f := p.list(context.Background(), nil)
			if f != nil || result["accountBinding"] != "a" {
				t.Error("lost account binding", f)
			}
		}()
	}
	group.Wait()
	if p.refresh != "second" || exchanges != 1 {
		t.Fatal("expected one rotation")
	}
	status, _ := p.status(context.Background(), nil)
	if len(status) != 2 || status["refreshAvailable"] != true || status["accessValid"] != true {
		t.Fatal("unexpected authorization status")
	}
}

func TestRefreshFailureDoesNotReplay(t *testing.T) {
	for _, tc := range []struct {
		code       int
		body, want string
	}{
		{400, "{}", "ACCOUNT_AUTH_REQUIRED"},
		{500, "{}", "GGG_HTTP_500"},
		{200, `{"scope":"account:characters","access_token":"new","refresh_token":"second","expires_in":300,"sub":"two"}`, "INVALID_TOKEN_RESPONSE"},
		{200, `{"scope":"account:characters","access_token":"new","refresh_token":"first","expires_in":300,"sub":"one"}`, "INVALID_TOKEN_RESPONSE"},
		{200, `{"scope":"account:other","access_token":"new","refresh_token":"second","expires_in":300,"sub":"one"}`, "INVALID_TOKEN_RESPONSE"},
	} {
		calls := 0
		p := expiring(func(*http.Request) *http.Response { calls++; return response(tc.code, tc.body) })
		_, f := p.list(context.Background(), nil)
		if f == nil || f.Code != tc.want || p.token != "" || p.refresh != "" || p.binding != "" || p.roster != nil {
			t.Fatal("uncleared grant", f)
		}
		_, f = p.list(context.Background(), nil)
		if f == nil || f.Code != "ACCOUNT_AUTH_REQUIRED" || calls != 1 {
			t.Fatal("replayed exchange")
		}
	}
}
func TestRefreshRespectsRateLimit(t *testing.T) {
	calls := 0
	p := expiring(func(*http.Request) *http.Response { calls++; return response(429, "{}") })
	for i := 0; i < 2; i++ {
		_, f := p.list(context.Background(), nil)
		if f == nil || f.Code != "RATE_LIMITED" || p.refresh != "first" || calls != 1 {
			t.Fatal("invalid cooldown")
		}
	}
}
