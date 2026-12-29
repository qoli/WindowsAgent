package codexremote

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type testVault struct {
	data      account
	private   *ecdsa.PrivateKey
	signs     int
	blockSave bool
}

func (v *testVault) read() (account, error) { return v.data, nil }
func (v *testVault) write(a account) error {
	if v.blockSave {
		return Code("remote_vault_write_failed")
	}
	v.data = a
	return nil
}
func (v *testVault) key(id string, create bool) (signer, error) {
	if create {
		var err error
		v.private, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
	}
	if v.private == nil {
		return nil, Code("missing_key")
	}
	return v, nil
}
func (v *testVault) public() []byte {
	b, _ := x509.MarshalPKIXPublicKey(&v.private.PublicKey)
	return b
}
func (v *testVault) close() {}
func (v *testVault) sign(h [32]byte) ([]byte, error) {
	v.signs++
	return ecdsa.SignASN1(rand.Reader, v.private, h[:])
}

// One isolated HTTPS/WSS peer, no real account, browser, profile or network.
// Verify proofs against the public SPKI actually received at registration.
type relayFixture struct {
	t                                                  *testing.T
	mu                                                 sync.Mutex
	endpoint                                           string
	calls                                              []string
	pkce                                               map[string]url.Values
	refresh, access, step, token, nonce, identity, key string
	pub                                                *ecdsa.PublicKey
	expires                                            time.Time
	thread, turn, mode                                 string
	submissions                                        []map[string]any
	paired                                             bool
}

func (s *relayFixture) browserResponse(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	q := u.Query()
	if !strings.HasPrefix(raw, s.endpoint+"/oauth/authorize?") || q.Get("originator") != clientName || q.Get("code_challenge_method") != "S256" || q.Get("client_id") != appID {
		return "", fmt.Errorf("unexpected authorization")
	}
	if q.Get("scope") == stepScope && (q.Get("reauth") != "remote_control" || q.Get("max_age") != "0") {
		return "", fmt.Errorf("expected step up")
	}
	code := randomToken(32)
	s.mu.Lock()
	s.pkce[code] = q
	s.mu.Unlock()
	redirect := q.Get("redirect_uri")
	if !strings.HasPrefix(redirect, "http://127.0.0.1:") || !strings.HasSuffix(redirect, callbackPath) {
		return "", fmt.Errorf("expected loopback")
	}
	return redirect + "?" + url.Values{"state": {q.Get("state")}, "code": {code}, "iss": {s.endpoint}, "scope": {q.Get("scope")}}.Encode(), nil
}

func (s *relayFixture) openBrowser(raw string, _ *callback) error {
	response, err := s.browserResponse(raw)
	if err != nil {
		return err
	}
	client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	r, err := client.Get(response)
	if err != nil {
		return err
	}
	r.Body.Close()
	if r.StatusCode != 200 {
		return fmt.Errorf("login rejected")
	}
	return nil
}

func newFixture(t *testing.T, mode string) (*relayFixture, *Controller, *testVault) {
	t.Helper()
	s := &relayFixture{t: t, mode: mode, thread: NewID(), turn: NewID(), pkce: map[string]url.Values{}}
	server := httptest.NewTLSServer(http.HandlerFunc(s.serve))
	t.Cleanup(server.Close)
	s.endpoint = server.URL
	v := &testVault{}
	c, err := newController(v, s.openBrowser)
	if err != nil {
		t.Fatal(err)
	}
	c.issuer = server.URL
	c.origin = server.URL
	c.http.Transport = server.Client().Transport
	c.callbacks = []string{"127.0.0.1:0"}
	t.Cleanup(c.Close)
	return s, c, v
}

func (s *relayFixture) verify(payload, sig string, expected map[string]any) {
	raw, err := base64.StdEncoding.DecodeString(payload)
	der, e := base64.StdEncoding.DecodeString(sig)
	sum := sha256.Sum256(raw)
	if err != nil || e != nil || s.pub == nil || !ecdsa.VerifyASN1(s.pub, sum[:], der) ||
		string(raw) != string(mustJSON(map[string]any{"domain": "codex-device-key-sign-payload/v1", "payload": expected})) {
		s.t.Error("invalid typed proof")
	}
}
func (s *relayFixture) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, r.URL.Path)
	if r.UserAgent() != clientName || r.Header.Get("originator") != clientName {
		s.t.Error("missing named identity")
	}
	output := func(o any) { w.Header().Set("Content-Type", "application/json"); w.Write(mustJSON(o)) }
	if r.URL.Path == "/oauth/token" {
		if r.ParseForm() != nil || r.Form.Get("client_id") != appID || r.Header.Get("Authorization") != "" {
			s.t.Error("invalid OAuth request")
		}
		scope := accountScope
		if r.Form.Get("grant_type") == "authorization_code" {
			code := r.Form.Get("code")
			req := s.pkce[code]
			delete(s.pkce, code)
			if req.Get("redirect_uri") != r.Form.Get("redirect_uri") || req.Get("code_challenge") != digest([]byte(r.Form.Get("code_verifier"))) {
				s.t.Error("PKCE mismatch")
			}
			scope = req.Get("scope")
		} else if r.Form.Get("refresh_token") != s.refresh || s.refresh == "" {
			s.t.Error("refresh mismatch")
		}
		auth := map[string]string{"chatgpt_account_id": "workspace", "chatgpt_account_user_id": "subject", "user_id": "alternate"}
		if s.mode == "different-user" {
			auth["user_id"] = "other"
		}
		if s.mode == "different-workspace" {
			auth["chatgpt_account_id"] = "other"
		}
		claims := map[string]any{"https://api.openai.com/auth": auth}
		token := "test." + base64.RawURLEncoding.EncodeToString(mustJSON(claims)) + "." + randomToken(32)
		g := grant{Access: token, Scope: &scope, Type: "Bearer"}
		if scope == accountScope {
			s.access = token
			s.refresh = randomToken(32)
			g.Refresh = s.refresh
		} else {
			s.step = token
		}
		output(g)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+s.access || r.Header.Get("ChatGPT-Account-Id") != "workspace" || s.access == "" {
		s.t.Error("incorrect grant")
	}
	switch r.URL.Path {
	case enrollPath + "/start", refreshPath + "/start":
		s.nonce = randomToken(32)
		c := challenge{Account: "alternate", Client: "fixture", ID: "challenge", Token: "challenge-token", Nonce: s.nonce, Expires: time.Now().Add(time.Minute).Unix(),
			Audience: enrollAudience, Purpose: enrollAudience, Origin: s.endpoint, Path: strings.TrimSuffix(r.URL.Path, "start") + "finish"}
		if r.URL.Path == refreshPath+"/start" {
			c.Identity = &s.identity
		}
		if s.mode == "wrong-origin" {
			c.Origin = "https://invalid.invalid"
		}
		if s.mode == "wrong-account" {
			c.Account = "other"
		}
		output(startResult{Client: c.Client, Account: c.Account, Challenge: c})
	case enrollPath + "/finish", refreshPath + "/finish":
		var body struct {
			Client   string            `json:"client_id"`
			Grant    string            `json:"step_up_token"`
			Identity map[string]string `json:"device_identity"`
			Proof    map[string]string `json:"device_key_proof"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Client != "fixture" {
			s.t.Error("invalid enrollment")
			return
		}
		if r.URL.Path == enrollPath+"/finish" {
			if s.pub != nil || body.Grant == "" || body.Grant != s.step || body.Identity["algorithm"] != algorithm || body.Identity["protection_class"] != protection {
				s.t.Error("invalid identity")
			}
			key, err := base64.StdEncoding.DecodeString(body.Identity["public_key_spki_der_base64"])
			pub, e := x509.ParsePKIXPublicKey(key)
			if err != nil || e != nil {
				s.t.Error("invalid public key")
				return
			}
			s.pub = pub.(*ecdsa.PublicKey)
			s.key = body.Identity["key_id"]
			s.identity = digest(mustJSON(map[string]string{"keyId": s.key, "algorithm": algorithm, "publicKeySpkiDerBase64": body.Identity["public_key_spki_der_base64"], "protectionClass": protection}))
		} else if body.Identity != nil || body.Grant != "" {
			s.t.Error("refresh cannot enroll")
		}
		p := body.Proof
		if p["key_id"] != s.key || p["challenge_token"] != "challenge-token" || p["algorithm"] != algorithm {
			s.t.Error("wrong proof metadata")
		}
		raw, _ := base64.StdEncoding.DecodeString(p["signed_payload_base64"])
		var times struct {
			Payload struct {
				Expires int64 `json:"challengeExpiresAt"`
			} `json:"payload"`
		}
		if json.Unmarshal(raw, &times) != nil || times.Payload.Expires <= time.Now().Unix() {
			s.t.Error("invalid expiration")
		}
		s.verify(p["signed_payload_base64"], p["signature_der_base64"], map[string]any{
			"accountUserId": "alternate", "audience": enrollAudience, "clientId": "fixture", "challengeId": "challenge",
			"challengeExpiresAt": times.Payload.Expires, "deviceIdentitySha256Base64url": s.identity, "nonce": s.nonce,
			"targetOrigin": s.endpoint, "targetPath": r.URL.Path, "type": "remoteControlClientEnrollment"})
		if s.mode == "lost" && r.URL.Path == enrollPath+"/finish" {
			w.WriteHeader(503)
			return
		}
		s.expires = time.Now().UTC().Add(time.Minute).Truncate(time.Second)
		s.token = randomToken(32)
		output(sessionGrant{Account: "alternate", Client: "fixture", Token: s.token, Expires: s.expires, Scopes: []string{sessionScope}})
	case pairPath:
		var body map[string]string
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["manual_pairing_code"] != "TEST-CODE" || body["client_id"] != "fixture" {
			s.t.Error("invalid pair")
		}
		s.paired = true
		w.WriteHeader(http.StatusNoContent)
	case control + "/clients/fixture/environments":
		if s.mode == "new-device" && !s.paired {
			output(map[string]any{"items": []any{}})
			return
		}
		if s.mode == "redirect" {
			http.Redirect(w, r, "/forbidden", 302)
			return
		}
		if s.mode == "cycle" {
			output(map[string]any{"items": []any{}, "cursor": "same"})
			return
		}
		output(map[string]any{"items": []any{map[string]any{"env_id": "desktop", "display_name": "Test Desktop", "online": s.mode != "offline"}}})
	case clientPath:
		if r.Header.Get("x-codex-protocol-version") != "3" || r.Header.Get("x-codex-client-id") != "fixture" || r.Header.Get("x-codex-client-session-token") != s.token {
			s.t.Error("invalid WS headers")
		}
		if s.mode == "redirect-ws" {
			http.Redirect(w, r, "/forbidden", 302)
			return
		}
		s.socket(w, r)
	default:
		s.t.Errorf("unexpected path %q", r.URL.Path)
		w.WriteHeader(404)
	}
}

func (s *relayFixture) socket(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		s.t.Error(err)
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(frameLimit)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	nonce := randomToken(32)
	proof := map[string]any{"clientId": "fixture", "accountUserId": "alternate", "audience": socketAudience, "purpose": socketAudience,
		"targetOrigin": s.endpoint, "targetPath": clientPath, "type": "device_key_challenge", "nonce": nonce, "sessionId": "session",
		"tokenSha256Base64url": digest([]byte(s.token)), "tokenExpiresAt": s.expires.Unix(), "scopes": []string{sessionScope}}
	if s.mode == "wrong-token" {
		proof["tokenSha256Base64url"] = "wrong"
	}
	if ws.Write(ctx, websocket.MessageText, mustJSON(proof)) != nil {
		return
	}
	_, raw, err := ws.Read(ctx)
	if err != nil {
		return
	}
	var reply map[string]string
	if json.Unmarshal(raw, &reply) != nil || reply["keyId"] != s.key || reply["type"] != "device_key_proof" {
		s.t.Error("invalid socket proof")
		return
	}
	delete(proof, "purpose")
	proof["type"] = "remoteControlClientConnection"
	s.verify(reply["signedPayloadBase64"], reply["signatureDerBase64"], proof)
	var seq uint64
	active := false
	var lastClient, lastText string
	var streamID string
	for requestID := uint64(1); ; requestID++ {
		_, raw, err = ws.Read(ctx)
		if err != nil {
			return
		}
		var packet envelope
		if json.Unmarshal(raw, &packet) != nil || packet.Sequence != requestID || packet.Client != "fixture" || packet.Env != "desktop" || !ValidUUID(packet.Stream) {
			s.t.Error("bad client envelope")
			return
		}
		if requestID == 1 {
			streamID = packet.Stream
		}
		if packet.Stream != streamID {
			s.t.Error("changed stream")
			return
		}
		if packet.Type == "client_closed" {
			return
		}
		var msg struct {
			ID     int            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal(packet.Message, &msg) != nil {
			s.t.Error("invalid RPC")
			return
		}
		send := func(result any) {
			p := envelope{address: address{"fixture", "desktop", packet.Stream, seq}, Type: "server_message", Message: mustJSON(result)}
			seq++
			_ = ws.Write(ctx, websocket.MessageText, mustJSON(p))
		}
		s.calls = append(s.calls, msg.Method)
		p := msg.Params
		if strings.HasPrefix(msg.Method, "thread/") || strings.HasPrefix(msg.Method, "turn/") {
			if p["threadId"] != s.thread {
				s.t.Error("wrong destination")
			}
		}
		var result any
		switch msg.Method {
		case "initialize":
			result = map[string]any{"platformOs": "macos", "codexHome": "/different-desktop/home"}
		case "initialized":
			continue
		case "remoteControl/status/read":
			send(map[string]any{"id": "unrelated", "method": "item/commandExecution/requestApproval"})
			env := "desktop"
			if s.mode == "other-host" {
				env = "other"
			}
			result = map[string]any{"status": "connected", "environmentId": env}
		case "thread/read":
			id, state := s.thread, "idle"
			if active {
				state = "active"
			}
			if s.mode == "other-thread" {
				id = NewID()
			}
			if s.mode == "unloaded" {
				state = "notLoaded"
			}
			result = map[string]any{"thread": map[string]any{"id": id, "status": map[string]string{"type": state}}}
		case "thread/turns/list":
			result = map[string]any{"data": []Turn{{ID: s.turn, Status: "inProgress"}}}
		case "thread/items/list":
			if p["turnId"] != s.turn {
				s.t.Error("wrong turn")
			}
			result = map[string]any{"data": []any{
				map[string]any{"turnId": s.turn, "item": map[string]any{"type": "agentMessage", "text": "F9｜測試", "phase": "commentary"}},
				map[string]any{"turnId": s.turn, "item": map[string]any{"type": "userMessage", "clientId": lastClient, "content": []any{map[string]any{"type": "text", "text": lastText}}}},
			}}
		case "turn/start", "turn/steer":
			input, ok := p["input"].([]any)
			if !ok || len(input) != 1 {
				s.t.Error("unexpected attachments")
				return
			}
			part := input[0].(map[string]any)
			if len(part) != 3 || part["type"] != "text" || !reflect.DeepEqual(part["text_elements"], []any{}) {
				s.t.Error("not plain text")
			}
			lastText = part["text"].(string)
			lastClient = p["clientUserMessageId"].(string)
			if !strings.HasPrefix(lastText, "[F9 ") || !strings.Contains(lastText, `C:\Screens\`) || !ValidUUID(lastClient) {
				s.t.Error("invalid remote input")
			}
			s.submissions = append(s.submissions, p)
			if !active && msg.Method == "turn/start" && p["expectedTurnId"] == nil {
				active = true
				result = map[string]any{"turn": Turn{ID: s.turn, Status: "inProgress"}}
			} else if active && msg.Method == "turn/steer" && p["expectedTurnId"] == s.turn {
				id := s.turn
				if s.mode == "turn-changed" {
					id = NewID()
				}
				result = map[string]any{"turnId": id}
			} else {
				s.t.Error("wrong start/steer")
				return
			}
		default:
			s.t.Errorf("unexpected method %q", msg.Method)
			return
		}
		send(map[string]any{"id": msg.ID, "result": result})
	}
}

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func (s *relayFixture) binding() Binding {
	return Binding{Host: fingerprint(s.endpoint, "fixture", "desktop"), Thread: s.thread, Policy: strings.Repeat("a", 64)}
}

func TestWindowsControllerLoopback(t *testing.T) {
	for _, mode := range []string{"ok", "turn-changed"} {
		t.Run(mode, func(t *testing.T) {
			s, c, v := newFixture(t, mode)
			ctx := context.Background()
			requireOK(t, c.Setup(ctx))
			c.access = "" // Restart between account setup and interactive enrollment.
			requireOK(t, c.Enroll(ctx))
			if v.data.State != "enrolled" || v.data.User != "alternate" {
				t.Fatal("bad enrollment state")
			}
			if c.Enroll(ctx) == nil {
				t.Fatal("duplicate enrollment")
			}
			if c.Pair(ctx, "invalid") == nil {
				t.Fatal("bad pair code")
			}
			requireOK(t, c.Pair(ctx, "test-code"))
			requireOK(t, c.Bind(ctx, s.binding()))
			if v.data.Binding != s.binding() {
				t.Fatal("binding not committed")
			}
			client, err := c.Connect(ctx)
			requireOK(t, err)
			defer client.Close()
			for n := 0; n < 2; n++ {
				expected, err := client.Plan(ctx)
				requireOK(t, err)
				if (n == 0 && expected != "") || (n == 1 && expected != s.turn) {
					t.Fatal("plan mismatch")
				}
				text := fmt.Sprintf("[F9 %d] 測試\nC:\\Screens\\%d.jpg", n, n)
				clientID := NewID()
				id, err := client.Submit(ctx, expected, clientID, text)
				if n == 1 && mode == "turn-changed" {
					if err != Code("steer_turn_changed") {
						t.Fatal(err)
					}
					break
				}
				requireOK(t, err)
				if id != s.turn {
					t.Fatal("expected same turn")
				}
				if _, err = client.Submit(ctx, expected, clientID, text); err == nil {
					t.Fatal("reused plan")
				}
				items, err := client.Items(ctx, id)
				requireOK(t, err)
				if len(items) != 2 || items[0].Text != text || items[0].ClientID != clientID || items[1].Text != "F9｜測試" {
					t.Fatal("unexpected transcript")
				}
			}
		})
	}
}

func TestReauthorizePreservesEnrolledController(t *testing.T) {
	for _, mode := range []string{"ok", "different-user", "different-workspace", "write-failed", "pending"} {
		t.Run(mode, func(t *testing.T) {
			s, c, v := newFixture(t, "ok")
			ctx := context.Background()
			requireOK(t, c.Setup(ctx))
			requireOK(t, c.Enroll(ctx))
			if mode == "pending" {
				c.state.State = "pending"
				v.data = c.state
			} else {
				requireOK(t, c.Bind(ctx, s.binding()))
			}
			prev, key := v.data, v.private
			v.blockSave = mode == "write-failed"
			s.mu.Lock()
			s.mode = mode
			s.mu.Unlock()
			err := c.Setup(ctx)
			if mode == "ok" || mode == "pending" {
				requireOK(t, err)
				if v.data.Refresh == prev.Refresh {
					t.Fatal("grant unchanged")
				}
				prev.Refresh = v.data.Refresh
			} else if err == nil {
				t.Fatal("accepted mismatched or uncommitted grant")
			}
			if v.private != key || v.data != prev || c.state != prev {
				t.Fatal("replaced enrollment or binding")
			}
		})
	}
}

func TestNoBlindEnrollmentRetry(t *testing.T) {
	s, c, v := newFixture(t, "lost")
	ctx := context.Background()
	requireOK(t, c.Setup(ctx))
	if c.Enroll(ctx) == nil || v.data.State != "pending" {
		t.Fatal("expected unconfirmed enrollment")
	}
	if c.Enroll(ctx) == nil {
		t.Fatal("re-enrolled")
	}
	requireOK(t, c.Verify(ctx))
	if c.State() != "enrolled" || v.signs != 2 {
		t.Fatal("did not verify same device")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.Count(strings.Join(s.calls, ","), enrollPath+"/finish") != 1 {
		t.Fatal("multiple registrations")
	}
}

func TestRejectUnverifiedControllerOrTargets(t *testing.T) {
	for mode, want := range map[string]Code{
		"wrong-origin": "invalid_remote_enrollment_challenge", "wrong-account": "remote_account_mismatch",
		"offline": "remote_host_offline", "redirect": "remote_request_failed", "redirect-ws": "remote_relay_unavailable",
		"cycle": "invalid_remote_cursor", "wrong-token": "invalid_remote_connection_challenge",
		"other-host": "remote_host_mismatch", "other-thread": "invalid_codex_destination", "unloaded": "shared_target_not_loaded",
	} {
		t.Run(mode, func(t *testing.T) {
			s, c, v := newFixture(t, mode)
			ctx := context.Background()
			requireOK(t, c.Setup(ctx))
			err := c.Enroll(ctx)
			if err == nil {
				err = c.Bind(ctx, s.binding())
			}
			if err != want || v.data.Binding != (Binding{}) {
				t.Fatalf("got %v, want %v", err, want)
			}
			if (mode == "wrong-origin" || mode == "wrong-account") && v.signs != 0 {
				t.Fatal("signed wrong identity")
			}
		})
	}
}

func TestRejectForeignCallback(t *testing.T) {
	cb := callback{host: "127.0.0.1:1455", state: "expected", issuer: "https://issuer.invalid", result: make(chan string, 1), expires: time.Now().Add(time.Minute)}
	for _, target := range []string{"/auth/callback?state=wrong&code=x", "/auth/callback?code=x&state=expected&state=expected", "/auth/callback?code=x&state=expected&iss=other", "/elsewhere?code=x&state=expected"} {
		req := httptest.NewRequest("GET", target, nil)
		req.Host = cb.host
		out := httptest.NewRecorder()
		cb.ServeHTTP(out, req)
		body, _ := io.ReadAll(out.Result().Body)
		if out.Code < 400 || len(cb.result) != 0 || strings.Contains(string(body), "expected") {
			t.Fatal("unsafe callback")
		}
	}
}
