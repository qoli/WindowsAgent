package codexremote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// Account, device and destination are a single per-user protected record.
// No runtime URL override, import of another app's grants or unauthenticated
// configuration of the target. Callers serialize access with instance.lock.
type account struct {
	Version                                                  int
	State, Workspace, User, Refresh, KeyID, Identity, Client string
	Binding                                                  Binding
}

type Binding struct {
	Host, Thread, Policy string
}

func (b Binding) valid() bool {
	return validHost(b.Host) && ValidUUID(b.Thread) && len(b.Policy) == 64
}
func (b Binding) ID() string {
	return fingerprint(b.Host, b.Thread, b.Policy)
}
func fingerprint(values ...string) string {
	data, _ := json.Marshal(values)
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum[:16])
}

type vault interface {
	read() (account, error)
	write(account) error
	key(id string, create bool) (signer, error)
}

type Controller struct {
	origin, issuer string
	callbacks      []string
	http           *http.Client
	notify         func(string, *callback) error
	lan            *lanPage
	vault          vault
	state          account
	access         string
	expires        time.Time
}

func newController(v vault, notify func(string, *callback) error) (*Controller, error) {
	a, err := v.read()
	if err != nil {
		return nil, err
	}
	if err = a.validate(); err != nil {
		return nil, err
	}
	return &Controller{
		origin: "https://chatgpt.com", issuer: oauthIssuer,
		callbacks: []string{"127.0.0.1:1455", "127.0.0.1:1457"}, notify: notify, vault: v, state: a,
		http: &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, IdleConnTimeout: 30 * time.Second, MaxResponseHeaderBytes: 64 << 10},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}
func (a account) validate() error {
	if a == (account{}) {
		return nil
	}
	if a.Version != 3 || !opaque(a.Refresh) || !opaque(a.Workspace) || !identifier(a.User, 256) || !ValidUUID(a.KeyID) || len(a.Identity) != 43 {
		return Code("invalid_remote_profile")
	}
	switch a.State {
	case "login":
		if a.Client != "" || a.Binding != (Binding{}) {
			return Code("invalid_remote_profile")
		}
	case "pending", "enrolled":
		if !opaque(a.Client) || len(a.Client) > 128 || (a.Binding != (Binding{}) && (!a.Binding.valid() || a.State != "enrolled")) {
			return Code("invalid_remote_profile")
		}
	default:
		return Code("invalid_remote_profile")
	}
	return nil
}

func (c *Controller) persist(next account) error {
	if err := next.validate(); err != nil {
		return err
	}
	if err := c.vault.write(next); err != nil {
		return err
	}
	c.state = next
	return nil
}

func (c *Controller) State() string {
	if c.state.State == "" {
		return "profile_missing"
	}
	return c.state.State
}
func (c *Controller) Binding() Binding { return c.state.Binding }
func (c *Controller) Close()           { c.http.CloseIdleConnections(); c.access = "" }

func (c *Controller) request(ctx context.Context, method, endpoint string, headers http.Header, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	var reader io.Reader
	content := "application/json"
	switch value := body.(type) {
	case nil:
	case url.Values:
		reader = strings.NewReader(value.Encode())
		content = "application/x-www-form-urlencoded"
	default:
		data, err := json.Marshal(body)
		if err != nil {
			return Code("invalid_remote_request")
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return Code("invalid_remote_request")
	}
	if headers != nil {
		req.Header = headers.Clone()
	}
	req.Header.Set("Content-Type", content)
	req.Header.Set("User-Agent", clientName)
	req.Header.Set("originator", clientName)
	resp, err := c.http.Do(req)
	if err != nil {
		if method == "GET" {
			return Code("remote_relay_unavailable")
		}
		return Code("remote_request_unconfirmed")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 401, 403:
		return Code("remote_authorization_required")
	case 200:
	case 204:
		if out != nil {
			return Code("remote_request_failed")
		}
	default:
		return Code("remote_request_failed")
	}
	if out == nil {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, requestLimit+1))
	if err != nil {
		return Code("remote_response_incomplete")
	}
	if len(raw) > requestLimit {
		return Code("remote_response_too_large")
	}
	return decode(raw, out)
}

func (c *Controller) headers() http.Header {
	h := http.Header{}
	h.Set("Authorization", "Bearer "+c.access)
	h.Set("ChatGPT-Account-Id", c.state.Workspace)
	h.Set("User-Agent", clientName)
	h.Set("originator", clientName)
	return h
}
func (c *Controller) post(ctx context.Context, path string, body, out any) error {
	return c.request(ctx, "POST", c.origin+path, c.headers(), body, out)
}

func (c *Controller) use(g grant) {
	c.access = g.Access
	ttl := int64(300)
	if g.Expires != nil {
		ttl = min(*g.Expires, 3600)
	}
	c.expires = time.Now().Add(time.Duration(ttl) * time.Second)
}

func (c *Controller) authorize(ctx context.Context) (claims, error) {
	if c.access != "" && time.Now().Add(15*time.Second).Before(c.expires) {
		return grant{Access: c.access}.identity()
	}
	g, err := c.exchange(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {c.state.Refresh}}, accountScope)
	if err != nil {
		return claims{}, err
	}
	a, err := g.identity()
	if err != nil || a.Workspace != c.state.Workspace || !a.matches(c.state.User) {
		return claims{}, Code("remote_account_mismatch")
	}
	if g.Refresh != "" {
		next := c.state
		next.Refresh = g.Refresh
		if err = c.persist(next); err != nil {
			return claims{}, err
		}
	}
	c.use(g)
	return a, nil
}

// Setup obtains the controller's own account grant. A fresh login can repair
// a revoked grant, but cannot replace a device, workspace or destination.
func (c *Controller) Setup(ctx context.Context) error {
	g, err := c.interactive(ctx, false)
	if err != nil {
		return err
	}
	a, err := g.identity()
	if err != nil {
		return err
	}
	if !opaque(g.Refresh) {
		return Code("remote_refresh_required")
	}
	state := c.state
	if state.State != "" {
		if state.Workspace != a.Workspace || !a.matches(state.User) {
			return Code("remote_account_mismatch")
		}
	} else {
		state = account{Version: 3, State: "login", Workspace: a.Workspace, User: a.first(), KeyID: NewID()}
		key, err := c.vault.key(state.KeyID, true)
		if err != nil {
			return err
		}
		defer key.close()
		state.Identity = device{keyID: state.KeyID, key: key}.identity()
	}
	state.Refresh = g.Refresh
	if err = c.persist(state); err != nil {
		return err
	}
	c.use(g)
	return nil
}

func (c *Controller) device() (device, error) {
	a := c.state
	key, err := c.vault.key(a.KeyID, false)
	if err != nil {
		return device{}, err
	}
	d := device{c.origin, a.User, a.Client, a.KeyID, key}
	if d.identity() != a.Identity {
		key.close()
		return device{}, Code("remote_device_mismatch")
	}
	return d, nil
}

func (c *Controller) Enroll(ctx context.Context) error {
	if c.state.State != "login" {
		return Code("remote_login_required_or_already_enrolled")
	}
	a, err := c.authorize(ctx)
	if err != nil {
		return err
	}
	var start startResult
	if err = c.post(ctx, enrollPath+"/start", struct{}{}, &start); err != nil {
		return err
	}
	if !a.matches(start.Account) || !opaque(start.Client) || len(start.Client) > 128 {
		return Code("remote_account_mismatch")
	}
	d, err := c.device()
	if err != nil {
		return err
	}
	defer d.key.close()
	d.client, d.account = start.Client, start.Account
	body, err := d.enrollment(start, func() (string, error) {
		stepCtx, cancel := context.WithDeadline(ctx, time.Unix(start.Challenge.Expires, 0))
		defer cancel()
		g, err := c.interactive(stepCtx, true)
		return g.Access, err
	})
	if err != nil {
		return err
	}
	next := c.state
	next.State, next.Client, next.User = "pending", d.client, d.account
	if err = c.persist(next); err != nil {
		return err
	}
	// The service may have committed the enrollment before losing the
	// response. Only Verify may move a surviving pending record forward.
	var s sessionGrant
	if err = c.post(ctx, enrollPath+"/finish", body, &s); err != nil {
		return err
	}
	if err = d.validate(s); err != nil {
		return err
	}
	next.State = "enrolled"
	return c.persist(next)
}

func (c *Controller) session(ctx context.Context, d device) (sessionGrant, error) {
	var s sessionGrant
	var start startResult
	if err := c.post(ctx, refreshPath+"/start", map[string]string{"client_id": d.client}, &start); err != nil {
		return s, err
	}
	body, err := d.enrollment(start, nil)
	if err != nil {
		return s, err
	}
	if err = c.post(ctx, refreshPath+"/finish", body, &s); err != nil {
		return s, err
	}
	return s, d.validate(s)
}

func (c *Controller) Verify(ctx context.Context) error {
	if c.state.State != "pending" {
		return Code("remote_enrollment_not_pending")
	}
	if _, err := c.authorize(ctx); err != nil {
		return err
	}
	d, err := c.device()
	if err != nil {
		return err
	}
	defer d.key.close()
	if _, err = c.session(ctx, d); err != nil {
		return err
	}
	next := c.state
	next.State = "enrolled"
	return c.persist(next)
}

type Host struct {
	Fingerprint string
	Name        string
	Online      bool
	environment string
}

func (c *Controller) Hosts(ctx context.Context) ([]Host, error) {
	if c.state.State != "enrolled" {
		return nil, Code("remote_enrollment_required")
	}
	if _, err := c.authorize(ctx); err != nil {
		return nil, err
	}
	base := c.origin + control + "/clients/" + url.PathEscape(c.state.Client) + "/environments?"
	params := url.Values{"limit": {"100"}}
	seen, ids := map[string]bool{}, map[string]bool{}
	var hosts []Host
	for n := 0; n < 32; n++ {
		var page struct {
			Items []struct {
				ID       string `json:"env_id"`
				Online   *bool  `json:"online"`
				Display  string `json:"display_name"`
				Name     string `json:"name"`
				HostName string `json:"host_name"`
			} `json:"items"`
			Cursor *string `json:"cursor"`
		}
		if err := c.request(ctx, "GET", base+params.Encode(), c.headers(), nil, &page); err != nil {
			return nil, err
		}
		if page.Items == nil {
			return nil, Code("invalid_remote_hosts")
		}
		for _, h := range page.Items {
			if !identifier(h.ID, 128) || h.Online == nil || len(hosts) >= 100 {
				return nil, Code("invalid_remote_hosts")
			}
			key := fingerprint(c.origin, c.state.Client, h.ID)
			if ids[key] {
				return nil, Code("ambiguous_remote_host")
			}
			ids[key] = true
			name := h.Display
			if name == "" {
				name = h.Name
			}
			if name == "" {
				name = h.HostName
			}
			if !identifier(name, 256) {
				name = ""
			}
			hosts = append(hosts, Host{key, name, *h.Online, h.ID})
		}
		if page.Cursor == nil {
			return hosts, nil
		}
		if !identifier(*page.Cursor, 1024) || seen[*page.Cursor] || len(hosts) >= 100 {
			return nil, Code("invalid_remote_cursor")
		}
		params.Set("cursor", *page.Cursor)
		seen[*page.Cursor] = true
	}
	return nil, Code("invalid_remote_cursor")
}

var validPair = regexp.MustCompile(`^[A-Za-z0-9]{8}$`).MatchString

func pairingCode(code string) string {
	code = strings.NewReplacer("-", "", " ", "", "\t", "").Replace(code)
	if !validPair(code) {
		return ""
	}
	return strings.ToUpper(code)
}

func (c *Controller) Pair(ctx context.Context, code string) error {
	code = pairingCode(code)
	if code == "" {
		return Code("invalid_pairing_code")
	}
	if c.state.State != "enrolled" {
		return Code("remote_enrollment_required")
	}
	if _, err := c.authorize(ctx); err != nil {
		return err
	}
	if err := c.post(ctx, pairPath, map[string]string{"client_id": c.state.Client, "manual_pairing_code": code[:4] + "-" + code[4:]}, nil); err != nil {
		if err == Code("remote_authorization_required") {
			return err
		}
		return Code("remote_pair_unconfirmed")
	}
	return nil
}

func (c *Controller) socket(ctx context.Context) (*websocket.Conn, error) {
	d, err := c.device()
	if err != nil {
		return nil, err
	}
	defer d.key.close()
	s, err := c.session(ctx, d)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, rpcTimeout)
	defer cancel()
	h := c.headers()
	h.Set("x-codex-client-id", d.client)
	h.Set("x-codex-protocol-version", "3")
	h.Set("x-codex-client-session-token", s.Token)
	ws, _, err := websocket.Dial(ctx, c.origin+clientPath, &websocket.DialOptions{HTTPClient: c.http, HTTPHeader: h})
	if err != nil {
		return nil, Code("remote_relay_unavailable")
	}
	ws.SetReadLimit(frameLimit)
	_, raw, err := ws.Read(ctx)
	var challenge socketChallenge
	if err != nil || decode(raw, &challenge) != nil {
		ws.CloseNow()
		return nil, Code("invalid_remote_connection_challenge")
	}
	proof, err := d.connection(challenge, s)
	if err != nil {
		ws.CloseNow()
		return nil, err
	}
	if err = ws.Write(ctx, websocket.MessageText, proof); err != nil {
		ws.CloseNow()
		return nil, Code("remote_connection_lost")
	}
	return ws, nil
}
