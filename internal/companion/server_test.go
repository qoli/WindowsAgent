package companion

import (
	"context"
	"crypto/sha256"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPairingAndOutputValidation(t *testing.T) {
	secret := strings.Repeat("a", 64)
	run := func(context.Context, Object) (Object, *Failure) { return Object{"unexpected": "private"}, nil }
	op := Operation{Input: Object{"type": "object"}, Output: Object{"type": "object", "additionalProperties": false}, Run: run}
	s, err := New(Skill{Metadata: Metadata{ID: "example", Version: "1", Description: "Read fixture", Effects: []string{"account.read"}}, Guide: "Fixture", Operations: map[string]Operation{"read": op}}, sha256.Sum256([]byte(secret)), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		key    string
		status int
	}{{"", 401}, {strings.Repeat("b", 64), 401}, {secret, 502}} {
		r := httptest.NewRequest("POST", "/v1/skills/example/versions/1/operations/read", strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+tt.key)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tt.status || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "private") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestNoPublicBinding(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:0", "[::]:0", "203.0.113.1:1234", "example.com:443"} {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := new(Server).Serve(ctx, addr, "", false); err == nil || !strings.Contains(err.Error(), "private IP") {
			t.Fatal(addr, err)
		}
	}
}
