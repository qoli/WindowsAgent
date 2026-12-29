package codexremote

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

const (
	oauthIssuer  = "https://auth.openai.com"
	appID        = "app_EMoamEEZ73f0CkXaXp7hrann"
	accountScope = "openid profile email offline_access api.connectors.read api.connectors.invoke"
	stepScope    = "codex.remote_control.enroll"
	callbackPath = "/auth/callback"
)

type grant struct {
	Access  string  `json:"access_token"`
	Refresh string  `json:"refresh_token"`
	Type    string  `json:"token_type"`
	Scope   *string `json:"scope"`
	Expires *int64  `json:"expires_in"`
}

type claims struct {
	Workspace   string `json:"chatgpt_account_id"`
	Account     string `json:"account_id"`
	AccountUser string `json:"chatgpt_account_user_id"`
	Alternate   string `json:"account_user_id"`
	User        string `json:"user_id"`
}

// Used only to cross-check the freshly issued account against the enroll
// response. These fields alone never authorize access.
func (g grant) identity() (claims, error) {
	var token struct {
		Auth claims `json:"https://api.openai.com/auth"`
	}
	parts := strings.Split(g.Access, ".")
	if len(parts) != 3 {
		return claims{}, Code("remote_account_mismatch")
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || decode(b, &token) != nil {
		return claims{}, Code("remote_account_mismatch")
	}
	a := token.Auth
	if a.Workspace == "" {
		a.Workspace = a.Account
	}
	if !opaque(a.Workspace) || len(a.Workspace) > 256 || a.first() == "" {
		return claims{}, Code("remote_account_mismatch")
	}
	return a, nil
}
func (a claims) first() string {
	for _, id := range []string{a.AccountUser, a.Alternate, a.User} {
		if identifier(id, 256) {
			return id
		}
	}
	return ""
}
func (a claims) matches(id string) bool {
	return identifier(id, 256) && (id == a.AccountUser || id == a.Alternate || id == a.User)
}

func (c *Controller) exchange(ctx context.Context, form url.Values, scope string) (grant, error) {
	form.Set("client_id", appID)
	var g grant
	if err := c.request(ctx, http.MethodPost, c.issuer+"/oauth/token", nil, form, &g); err != nil {
		return grant{}, err
	}
	if !opaque(g.Access) || (g.Refresh != "" && !opaque(g.Refresh)) || (g.Type != "" && !strings.EqualFold(g.Type, "bearer")) || (g.Expires != nil && *g.Expires <= 0) {
		return grant{}, Code("remote_authorization_required")
	}
	if g.Scope != nil && !sameScope(*g.Scope, scope) {
		return grant{}, Code("remote_scope_mismatch")
	}
	return g, nil
}

func sameScope(actual, required string) bool {
	got, want := strings.Fields(actual), strings.Fields(required)
	slices.Sort(got)
	slices.Sort(want)
	return slices.Equal(got, want)
}

type callback struct {
	host, state, issuer, scope string
	expires                    time.Time
	used                       atomic.Bool
	result                     chan string
}

func (cb *callback) parse(raw string) (string, bool) {
	if len(raw) > 32<<10 {
		return "", false
	}
	q, err := url.ParseQuery(raw)
	valid := err == nil && len(q) <= 12 && q.Get("state") == cb.state && (!q.Has("iss") || q.Get("iss") == cb.issuer)
	if q.Has("access_token") || q.Has("refresh_token") || q.Has("id_token") || q.Has("code_verifier") {
		return "", false
	}
	if q.Has("scope") && !sameScope(q.Get("scope"), cb.scope) {
		return "", false
	}
	for _, v := range q {
		valid = valid && len(v) == 1
	}
	if !valid || q.Has("error") == q.Has("code") {
		return "", false
	}
	if q.Has("error") {
		return "", true
	}
	code := q.Get("code")
	return code, opaque(code)
}

func (cb *callback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if r.Method != "GET" || r.Host != cb.host || r.URL.IsAbs() || r.URL.EscapedPath() != callbackPath || r.URL.Fragment != "" {
		http.NotFound(w, r)
		return
	}
	cb.accept(w, r.URL.RawQuery)
}

// Both browser paths share the same deadline and exactly one exchange, even
// after the controller has drained the buffered result.
func (cb *callback) accept(w http.ResponseWriter, query string) {
	switch cb.consume(query) {
	case 400:
		http.Error(w, "網址與本次授權不符。請返回上一頁，貼上這次跳轉後的完整網址。", 400)
	case 410:
		http.Error(w, "授權已逾時。", 410)
	case 409:
		http.Error(w, "這次授權已收到回覆。", 409)
	case 403:
		http.Error(w, "授權已取消。", 400)
	case 200:
		io.WriteString(w, "Windows 已收到授權回覆。請返回設定頁或對話查看結果。")
	}
}

func (cb *callback) consume(query string) int {
	code, valid := cb.parse(query)
	if !valid {
		return http.StatusBadRequest
	}
	if !time.Now().Before(cb.expires) {
		return http.StatusGone
	}
	if !cb.used.CompareAndSwap(false, true) {
		return http.StatusConflict
	}
	cb.result <- code
	if code == "" {
		return http.StatusForbidden
	}
	return http.StatusOK
}

func randomToken(size int) string {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		panic("random source unavailable")
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func serveCallback(ln net.Listener, handler http.Handler) (<-chan struct{}, func()) {
	server := &http.Server{Handler: handler, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, MaxHeaderBytes: 32 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	done := make(chan struct{})
	go func() { defer close(done); _ = server.Serve(ln) }()
	return done, func() {
		shutdown, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if server.Shutdown(shutdown) != nil {
			_ = server.Close()
		}
		<-done
	}
}

func (cb *callback) authorizationURL(step bool, challenge string) (string, string) {
	redirect := "http://" + cb.host + callbackPath
	scope := accountScope
	q := url.Values{"response_type": {"code"}, "client_id": {appID}, "originator": {clientName}, "redirect_uri": {redirect}, "state": {cb.state}, "code_challenge_method": {"S256"}, "code_challenge": {challenge}}
	if step {
		scope = stepScope
		q.Set("reauth", "remote_control")
		q.Set("max_age", "0")
	}
	q.Set("scope", scope)
	return cb.issuer + "/oauth/authorize?" + q.Encode(), scope
}

func (c *Controller) interactive(ctx context.Context, step bool) (grant, error) {
	if c.notify == nil {
		return grant{}, Code("remote_harness_required")
	}
	var ln net.Listener
	var err error
	for _, addr := range c.callbacks {
		ln, err = net.Listen("tcp4", addr)
		if err == nil {
			break
		}
	}
	if ln == nil {
		return grant{}, Code("remote_callback_port_busy")
	}
	wait, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	expires, _ := wait.Deadline()
	cb := &callback{host: ln.Addr().String(), state: randomToken(32), issuer: c.issuer, result: make(chan string, 1), expires: expires}
	verifier := randomToken(48)
	redirect := "http://" + cb.host + callbackPath
	link, scope := cb.authorizationURL(step, digest([]byte(verifier)))
	cb.scope = scope
	done, closeServer := serveCallback(ln, cb)
	defer closeServer()
	var pageDone <-chan struct{}
	if c.lan != nil {
		page, err := c.lan.listen()
		if err != nil {
			return grant{}, err
		}
		stopped, closePage := serveCallback(page, c.lan.handler(cb))
		defer closePage()
		pageDone = stopped
	}
	if err := c.notify(link, cb); err != nil {
		return grant{}, Code("remote_notification_failed")
	}
	select {
	case <-done:
		return grant{}, Code("remote_callback_closed")
	case <-pageDone:
		return grant{}, Code("remote_lan_page_closed")
	case <-wait.Done():
		return grant{}, Code("remote_authorization_timeout")
	case code := <-cb.result:
		if wait.Err() != nil {
			return grant{}, Code("remote_authorization_timeout")
		}
		if code == "" {
			return grant{}, Code("remote_authorization_required")
		}
		return c.exchange(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {redirect}}, scope)
	}
}
