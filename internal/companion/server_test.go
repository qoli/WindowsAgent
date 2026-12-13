package companion

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOutputValidationWithoutClientCredentials(t *testing.T) {
	run := func(context.Context, Object) (Object, *Failure) { return Object{"unexpected": "private"}, nil }
	op := Operation{Input: Object{"type": "object"}, Output: Object{"type": "object", "additionalProperties": false}, Run: run}
	s, err := New(Skill{Metadata: Metadata{ID: "example", Version: "1", Description: "Read fixture", Effects: []string{"account.read"}}, Guide: "Fixture", Operations: map[string]Operation{"read": op}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/v1/skills/example/versions/1/operations/read", strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 502 || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "private") {
		t.Fatal(w.Code, w.Body.String())
	}
}
