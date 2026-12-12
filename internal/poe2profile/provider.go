package poe2profile

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/companion"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

const scope = "account:characters"
const endpoint = "https://api.pathofexile.com/character/poe2"

func fail(code string, status int) *failure { return &failure{Code: code, Status: status} }
func (p *provider) begin(_ context.Context, in obj) (obj, *failure) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Now().Before(p.expires) {
		return nil, fail("ALREADY_AUTHORIZED", 409)
	}
	p.app = in["clientId"].(string)
	p.contact = in["contact"].(string)
	p.redirect = "http://127.0.0.1:" + strconv.Itoa(int(in["port"].(float64))) + "/callback"
	p.state = companion.ID()
	var secret [32]byte
	rand.Read(secret[:])
	p.verifier = base64.RawURLEncoding.EncodeToString(secret[:])
	hash := sha256.Sum256([]byte(p.verifier))
	p.pendingUntil = time.Now().Add(5 * time.Minute)
	q := url.Values{"client_id": {p.app}, "response_type": {"code"}, "scope": {scope}, "state": {p.state}, "redirect_uri": {p.redirect}, "code_challenge": {base64.RawURLEncoding.EncodeToString(hash[:])}, "code_challenge_method": {"S256"}}
	return obj{"url": "https://www.pathofexile.com/oauth/authorize?" + q.Encode()}, nil
}
func (p *provider) finish(ctx context.Context, in obj) (obj, *failure) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state == "" || in["state"] != p.state || time.Now().After(p.pendingUntil) {
		return nil, fail("INVALID_OAUTH_STATE", 400)
	}
	form := url.Values{"client_id": {p.app}, "grant_type": {"authorization_code"}, "scope": {scope}, "code": {in["code"].(string)}, "redirect_uri": {p.redirect}, "code_verifier": {p.verifier}}
	p.state = ""
	p.verifier = ""
	var t struct {
		Access  string `json:"access_token"`
		Scope   string
		Expires int `json:"expires_in"`
	}
	if f := p.request(ctx, "https://www.pathofexile.com/oauth/token", form, &t); f != nil {
		return nil, f
	}
	if t.Scope != scope || t.Access == "" || t.Expires <= 0 {
		return nil, fail("INVALID_TOKEN_RESPONSE", 502)
	}
	p.token = t.Access
	p.expires = time.Now().Add(time.Duration(t.Expires) * time.Second)
	p.binding = companion.ID()
	p.roster = nil
	return obj{"scope": scope}, nil
}

func (p *provider) request(ctx context.Context, target string, form url.Values, out any) *failure {
	if wait := time.Until(p.blocked); wait > 0 {
		return &failure{Code: "RATE_LIMITED", Status: 429, RetryAfter: int(wait.Seconds()) + 1}
	}
	var req *http.Request
	var err error
	if form != nil {
		req, err = http.NewRequestWithContext(ctx, "POST", target, strings.NewReader(form.Encode()))
	} else {
		if p.token == "" || !time.Now().Before(p.expires) {
			return fail("ACCOUNT_AUTH_REQUIRED", 401)
		}
		req, err = http.NewRequestWithContext(ctx, "GET", target, nil)
	}
	if err != nil {
		return fail("INVALID_REQUEST", 500)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req.Header.Set("Authorization", "Bearer "+p.token)
	}
	req.Header.Set("User-Agent", "OAuth "+p.app+"/1.0.0 (contact: "+p.contact+")")
	req.Header.Set("Accept", "application/json")
	r, err := p.client.Do(req)
	if err != nil {
		return fail("GGG_TRANSPORT", 502)
	}
	defer r.Body.Close()
	if r.StatusCode == 429 {
		n, e := strconv.Atoi(r.Header.Get("Retry-After"))
		if e != nil || n < 1 || n > 86400 {
			n = 60
		}
		p.blocked = time.Now().Add(time.Duration(n) * time.Second)
		return &failure{Code: "RATE_LIMITED", Status: 429, RetryAfter: n}
	}
	if r.StatusCode == 401 {
		p.expires = time.Time{}
		p.token = ""
		p.roster = nil
		return fail("ACCOUNT_AUTH_REQUIRED", 401)
	}
	if r.StatusCode != 200 {
		return fail("GGG_HTTP_"+strconv.Itoa(r.StatusCode), 502)
	}
	const limit = 8 << 20
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return fail("GGG_BODY_READ", 502)
	}
	if len(data) > limit {
		return fail("GGG_BODY_TOO_LARGE", 502)
	}
	if err := strictjson.Validate(data); err != nil {
		if strings.HasPrefix(err.Error(), "duplicate JSON object key") {
			return fail("GGG_DUPLICATE_FIELD", 502)
		}
		return fail("GGG_INVALID_JSON", 502)
	}
	if err := json.Unmarshal(data, out); err != nil {
		if _, ok := err.(*json.UnmarshalTypeError); ok {
			return fail("GGG_UNEXPECTED_TYPE", 502)
		}
		return fail("GGG_DECODE_FAILED", 502)
	}
	return nil
}
