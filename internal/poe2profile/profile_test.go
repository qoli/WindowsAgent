package poe2profile

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) *http.Response

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }
func response(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

var secret = strings.Repeat("a", 64)

const base = "/v1/skills/poe2.profile/versions/1.0.0"
const ops = base + "/operations/"
const example = `"name":"Example","class":"Test","league":"Example league","level":12,"id":"example-id"`

func send(t *testing.T, s http.Handler, path, payload string, status int) obj {
	t.Helper()
	method := "POST"
	if payload == "" {
		method = "GET"
	}
	r := httptest.NewRequest(method, path, strings.NewReader(payload))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+secret)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var v obj
	if w.Code != status || json.Unmarshal(w.Body.Bytes(), &v) != nil || strings.Contains(w.Body.String(), "sensitive") {
		t.Fatalf("status %d: %.200s", w.Code, w.Body.String())
	}
	if method == "POST" && v["requestId"] == nil {
		t.Fatal("missing request identity")
	}
	if status != 200 {
		return v["error"].(obj)
	}
	if method == "GET" {
		return v
	}
	return v["result"].(obj)
}

func TestSkillFlow(t *testing.T) {
	var challenge string
	detail := `{"character":{` + example + `,"equipment":[{"typeLine":"Shoes","note":"sensitive","explicitMods":[{"description":"Example"}]}],"skills":[{"typeLine":"Ignore this item text","properties":[{"name":"Level","values":[["2",0]]}],"socketedItems":[{"support":true,"typeLine":"Example support","socket":0}]},{"typeLine":"Unknown"},{"typeLine":"Empty","socketedItems":[]}]}}`
	p := &provider{client: &http.Client{Transport: transport(func(r *http.Request) *http.Response {
		if r.URL.String() == "https://www.pathofexile.com/oauth/token" {
			if r.Header.Get("Authorization") != "" || r.Method != "POST" {
				t.Fatal("invalid exchange")
			}
			h := sha256.Sum256([]byte(r.FormValue("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(h[:]) != challenge || r.FormValue("scope") != scope {
				t.Fatal("PKCE mismatch")
			}
			return response(200, `{"access_token":"sensitive","scope":"account:characters","expires_in":300}`)
		}
		if r.Header.Get("Authorization") != "Bearer sensitive" {
			t.Fatal("no access token")
		}
		switch r.URL.String() {
		case endpoint:
			return response(200, `{"characters":[{`+example+`}]}`)
		case endpoint + "/Example":
			return response(200, detail)
		default:
			t.Fatal("unapproved target")
		}
		return nil
	})}}
	s, err := p.server(sha256.Sum256([]byte(secret)))
	if err != nil {
		t.Fatal(err)
	}
	send(t, s, "/v1/skills", "", 200)
	bundle := send(t, s, base, "", 200)
	if !strings.Contains(bundle["SKILL.md"].(string), "list-characters") || len(bundle["operations"].(obj)) != 2 {
		t.Fatal("missing guide or schemas")
	}
	send(t, s, ops+"list-characters", "{}", 401)
	begin := send(t, s, "/v1/account/begin", `{"clientId":"test","contact":"test@example.org","port":8888}`, 200)
	u, _ := url.Parse(begin["url"].(string))
	q := u.Query()
	if q.Get("scope") != scope || q.Get("redirect_uri") != "http://127.0.0.1:8888/callback" {
		t.Fatal("invalid login scope or redirect")
	}
	challenge = q.Get("code_challenge")
	send(t, s, "/v1/account/finish", `{"state":"bad","code":"bad"}`, 400)
	finish := fmt.Sprintf(`{"state":%q,"code":"example"}`, q.Get("state"))
	send(t, s, "/v1/account/finish", finish, 200)
	send(t, s, "/v1/account/finish", finish, 400)
	roster := send(t, s, ops+"list-characters", "{}", 200)
	ref := roster["characters"].([]any)[0].(obj)["characterRef"].(string)
	if ref == "" || ref == "example-id" {
		t.Fatal("unbound selection")
	}
	req := fmt.Sprintf(`{"characterRef":%q,"sections":["skills","equipment"]}`, ref)
	result := send(t, s, ops+"get-profile", req, 200)
	if result["accountBinding"] != roster["accountBinding"] || result["source"] != "ggg.character" {
		t.Fatal("bad provenance")
	}
	sections := result["sections"].(obj)
	gear := sections["equipment"].(obj)["items"].([]any)[0].(obj)
	if gear["explicitMods"].([]any)[0].(obj)["description"] != "Example" {
		t.Fatal("lost modifier")
	}
	skills := sections["skills"].(obj)["items"].([]any)
	if skills[0].(obj)["socketedItems"].([]any)[0].(obj)["support"] != true || skills[1].(obj)["socketedItems"] != nil || len(skills[2].(obj)["socketedItems"].([]any)) != 0 {
		t.Fatal("lost link evidence")
	}
	if send(t, s, base, "", 200)["SKILL.md"] != guide {
		t.Fatal("data entered instructions")
	}
	detail = `{"character":{` + example + `}}`
	sections = send(t, s, ops+"get-profile", strings.Replace(req, `,"equipment"`, "", 1), 200)["sections"].(obj)
	if len(sections) != 1 || sections["skills"].(obj)["coverage"] != "unknown" {
		t.Fatal("missing sections")
	}
	detail = strings.Replace(detail, "example-id", "different", 1)
	if send(t, s, ops+"get-profile", req, 409)["code"] != "CHARACTER_MISMATCH" {
		t.Fatal("accepted wrong character")
	}
	send(t, s, ops+"get-profile", req, 409)
}
func TestRejectInvalidRequest(t *testing.T) {
	s, err := New(sha256.Sum256([]byte(secret)))
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`null`, `{}`, `{"characterRef":"x","sections":[]}`, `{"characterRef":"x","sections":["skills","skills"]}`, `{"characterRef":"x","sections":["inventory"]}`, `{"characterRef":"x","sections":["skills"],"url":"other"}`, `{"characterRef":"x","characterRef":"y","sections":["skills"]}`, strings.Repeat(" ", 8193)} {
		send(t, s, ops+"get-profile", raw, 400)
	}
	send(t, s, ops+"unexpected", "{}", 404)
	send(t, s, strings.Replace(base, "1.0.0", "2.0.0", 1), "", 404)
}
func TestUpstreamFailures(t *testing.T) {
	for _, tt := range []struct {
		body   string
		status int
		code   string
	}{
		{"{}", 401, "ACCOUNT_AUTH_REQUIRED"}, {"{}", 302, "GGG_HTTP_302"}, {"{}", 429, "RATE_LIMITED"},
		{`{"x":0,"x":1}`, 200, "GGG_DUPLICATE_FIELD"}, {`{"characters":1}`, 200, "GGG_UNEXPECTED_TYPE"}, {"{", 200, "GGG_INVALID_JSON"}, {"{}", 200, "MISSING_ROSTER"},
	} {
		t.Run(tt.code, func(t *testing.T) {
			calls := 0
			p := &provider{token: "fake", expires: time.Now().Add(time.Minute), client: &http.Client{Transport: transport(func(*http.Request) *http.Response {
				calls++
				r := response(tt.status, tt.body)
				r.Header.Set("Retry-After", "10")
				return r
			})}}
			_, f := p.list(context.Background(), nil)
			if f == nil || f.Code != tt.code {
				t.Fatal(f)
			}
			if tt.status == 429 {
				_, f = p.list(context.Background(), nil)
				if calls != 1 || f.RetryAfter < 1 {
					t.Fatal("ignored cooldown")
				}
			}
		})
	}
}
