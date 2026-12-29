package codexremote

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"
)

const (
	algorithm      = "ecdsa_p256_sha256"
	protection     = "os_protected_nonextractable"
	enrollAudience = "remote_control_client_enrollment"
	socketAudience = "remote_control_client_websocket"
	sessionScope   = "remote_control_controller_websocket"
	control        = "/backend-api/codex/remote/control"
	clientPath     = control + "/client"
	enrollPath     = clientPath + "/enroll"
	refreshPath    = clientPath + "/refresh"
	pairPath       = "/backend-api/wham/remote/control/client/pair"
)

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func opaque(s string) bool {
	return len(s) > 0 && len(s) <= 16384 && strings.IndexFunc(s, func(r rune) bool { return r < '!' || r > '~' }) < 0
}

func validNonce(s string) bool {
	if len(s) < 43 || len(s) > 684 || !opaque(s) {
		return false
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return err == nil && len(data) >= 32
}

// Implementations retain the private key. Only typed, fully validated challenges
// are signed. The Windows provider returns ASN.1 DER signatures.
type signer interface {
	public() []byte
	sign([32]byte) ([]byte, error)
	close()
}

type device struct {
	origin, account, client, keyID string
	key                            signer
}

func (d device) identity() string {
	raw, _ := json.Marshal(map[string]string{
		"algorithm": algorithm, "keyId": d.keyID, "protectionClass": protection,
		"publicKeySpkiDerBase64": base64.StdEncoding.EncodeToString(d.key.public()),
	})
	return digest(raw)
}
func (d device) proof(payload map[string]any) (string, string, error) {
	data, err := json.Marshal(map[string]any{"domain": "codex-device-key-sign-payload/v1", "payload": payload})
	if err != nil {
		return "", "", Code("invalid_remote_proof")
	}
	signature, err := d.key.sign(sha256.Sum256(data))
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(data), base64.StdEncoding.EncodeToString(signature), nil
}

type challenge struct {
	Client   string  `json:"client_id"`
	Account  string  `json:"account_user_id"`
	Purpose  string  `json:"purpose"`
	Audience string  `json:"audience"`
	Origin   string  `json:"target_origin"`
	Path     string  `json:"target_path"`
	ID       string  `json:"challenge_id"`
	Token    string  `json:"challenge_token"`
	Expires  int64   `json:"challenge_expires_at"`
	Nonce    string  `json:"nonce"`
	Identity *string `json:"device_identity_hash"`
}
type startResult struct {
	Client    string    `json:"client_id"`
	Account   string    `json:"account_user_id"`
	Challenge challenge `json:"device_key_challenge"`
}

func (d device) enrollment(r startResult, stepUp func() (string, error)) (map[string]any, error) {
	c := r.Challenge
	path := refreshPath + "/finish"
	if stepUp != nil {
		path = enrollPath + "/finish"
	}
	if r.Client != d.client || r.Account != d.account || c.Account != d.account || c.Client != d.client ||
		c.Purpose != enrollAudience || c.Audience != enrollAudience || c.Origin != d.origin || c.Path != path ||
		!identifier(c.ID, 256) || c.Expires <= time.Now().Unix() || !validNonce(c.Nonce) || !opaque(c.Token) {
		return nil, Code("invalid_remote_enrollment_challenge")
	}
	id := d.identity()
	if (c.Identity == nil && stepUp == nil) || (c.Identity != nil && *c.Identity != id) {
		return nil, Code("remote_device_mismatch")
	}
	body := map[string]any{"client_id": d.client}
	if stepUp != nil {
		grant, err := stepUp()
		if err != nil {
			return nil, err
		}
		if !opaque(grant) {
			return nil, Code("remote_authorization_required")
		}
		if c.Expires <= time.Now().Unix() {
			return nil, Code("remote_challenge_expired")
		}
		body["step_up_token"] = grant
		body["device_identity"] = map[string]string{
			"key_id": d.keyID, "algorithm": algorithm, "protection_class": protection,
			"public_key_spki_der_base64": base64.StdEncoding.EncodeToString(d.key.public()),
		}
	}
	payload, sig, err := d.proof(map[string]any{
		"accountUserId": d.account, "audience": enrollAudience, "challengeExpiresAt": c.Expires,
		"challengeId": c.ID, "clientId": d.client, "deviceIdentitySha256Base64url": id,
		"nonce": c.Nonce, "targetOrigin": d.origin, "targetPath": path, "type": "remoteControlClientEnrollment",
	})
	if err != nil {
		return nil, err
	}
	body["device_key_proof"] = map[string]string{
		"algorithm": algorithm, "key_id": d.keyID, "challenge_token": c.Token,
		"signature_der_base64": sig, "signed_payload_base64": payload,
	}
	return body, nil
}

type sessionGrant struct {
	Account string    `json:"account_user_id"`
	Client  string    `json:"client_id"`
	Scopes  []string  `json:"scopes"`
	Token   string    `json:"remote_control_token"`
	Expires time.Time `json:"expires_at"`
}

func (d device) validate(s sessionGrant) error {
	if s.Account != d.account || s.Client != d.client || len(s.Scopes) != 1 || s.Scopes[0] != sessionScope || !opaque(s.Token) {
		return Code("invalid_remote_session")
	}
	if s.Expires.Unix() <= time.Now().Unix() {
		return Code("remote_session_expired")
	}
	return nil
}

type socketChallenge struct {
	Type      string   `json:"type"`
	Account   string   `json:"accountUserId"`
	Client    string   `json:"clientId"`
	Purpose   string   `json:"purpose"`
	Audience  string   `json:"audience"`
	Origin    string   `json:"targetOrigin"`
	Path      string   `json:"targetPath"`
	SessionID string   `json:"sessionId"`
	Nonce     string   `json:"nonce"`
	Scopes    []string `json:"scopes"`
	Expires   int64    `json:"tokenExpiresAt"`
	Hash      string   `json:"tokenSha256Base64url"`
}

func (d device) connection(c socketChallenge, s sessionGrant) ([]byte, error) {
	if err := d.validate(s); err != nil {
		return nil, err
	}
	if c.Type != "device_key_challenge" || c.Client != d.client || c.Account != d.account ||
		c.Purpose != socketAudience || c.Audience != socketAudience || c.Origin != d.origin || c.Path != clientPath ||
		c.Expires != s.Expires.Unix() || !validNonce(c.Nonce) || !identifier(c.SessionID, 256) ||
		len(c.Scopes) != 1 || c.Scopes[0] != sessionScope ||
		subtle.ConstantTimeCompare([]byte(c.Hash), []byte(digest([]byte(s.Token)))) != 1 {
		return nil, Code("invalid_remote_connection_challenge")
	}
	payload, sig, err := d.proof(map[string]any{
		"accountUserId": d.account, "audience": socketAudience, "clientId": d.client,
		"nonce": c.Nonce, "scopes": c.Scopes, "sessionId": c.SessionID, "targetOrigin": d.origin,
		"targetPath": clientPath, "tokenExpiresAt": c.Expires, "tokenSha256Base64url": c.Hash,
		"type": "remoteControlClientConnection",
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]string{
		"type": "device_key_proof", "algorithm": algorithm, "keyId": d.keyID,
		"signatureDerBase64": sig, "signedPayloadBase64": payload,
	})
}
