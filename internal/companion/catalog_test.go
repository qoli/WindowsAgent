package companion

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func fixtureSkill(id string) Skill {
	return Skill{
		Metadata: Metadata{ID: id, Version: "1.0.0", Description: "A fixture", Effects: []string{"account.read"}},
		Guide:    "Read " + id,
		Operations: map[string]Operation{
			"read": {Input: Object{"type": "object", "additionalProperties": false}, Output: Object{"type": "object", "required": []string{"source"}}, Run: func(context.Context, Object) (Object, *Failure) { return Object{"source": id}, nil }},
		},
	}
}

func call(t *testing.T, s *Server, method, path, secret string, status int) []byte {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	resp := w.Result()
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != status || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("%s returned %d, err=%v", path, resp.StatusCode, err)
	}
	return raw
}

func TestCatalogBindsEachBundleVersionAndOperation(t *testing.T) {
	secret := strings.Repeat("a", 64)
	auth := sha256.Sum256([]byte(secret))
	a, b := fixtureSkill("z.example"), fixtureSkill("a.example")
	s, err := New(a, auth, map[string]Operation{"status": a.Operations["read"]}, b)
	if err != nil {
		t.Fatal(err)
	}
	delete(a.Operations, "read")
	a.Effects[0] = "changed"
	raw := call(t, s, http.MethodGet, "/v1/skills", secret, 200)
	var catalog struct {
		Protocol     int
		Skills       []catalogEntry
		AccountSkill string
	}
	if err := json.Unmarshal(raw, &catalog); err != nil || catalog.Protocol != 1 || len(catalog.Skills) != 2 || catalog.Skills[0].ID != b.ID || catalog.AccountSkill != a.ID || s.Digest != digest(raw) {
		t.Fatalf("invalid catalog: %v", err)
	}
	if strings.Contains(string(raw), "SKILL.md") || strings.Contains(string(raw), "result") || strings.Contains(string(raw), "changed") {
		t.Fatal("catalog must contain immutable metadata only")
	}
	for _, entry := range catalog.Skills {
		base := "/v1/skills/" + entry.ID + "/versions/" + entry.Version
		bundle := call(t, s, http.MethodGet, base, secret, 200)
		if digest(bundle) != entry.BundleSHA256 {
			t.Fatal("pin mismatch")
		}
		path := base + "/operations/read"
		data := call(t, s, http.MethodPost, path, secret, 200)
		var reply struct {
			SkillID, Version, RequestID string
			Result                      struct{ Source string }
		}
		if err := json.Unmarshal(data, &reply); err != nil || reply.RequestID == "" || reply.SkillID != entry.ID || reply.Version != entry.Version || reply.Result.Source != entry.ID {
			t.Fatalf("misrouted %s response %s", entry.ID, data)
		}
		call(t, s, http.MethodPost, path, strings.Repeat("b", 64), 401)
		for _, invalid := range []string{strings.Replace(path, "1.0.0", "1.0.1", 1), path + "?alias", path + "?", path + "/other", strings.Replace(path, "/read", "/%72ead", 1)} {
			call(t, s, http.MethodPost, invalid, secret, 404)
		}
	}
	status := call(t, s, http.MethodPost, "/v1/account/status", secret, 200)
	if !strings.Contains(string(status), `"skillId":"z.example"`) {
		t.Fatal("the sorted catalog changed account ownership")
	}
	legacy, err := New(b, auth, nil)
	if err != nil {
		t.Fatal(err)
	}
	bundle := call(t, legacy, "GET", "/v1/skills/a.example/versions/1.0.0", secret, 200)
	if legacy.Digest != digest(bundle) || legacy.readiness("", "", false, false)["bundleSha256"] != legacy.Digest {
		t.Fatal("legacy digest contract changed")
	}
	if s.readiness("", "", true, true)["catalogSha256"] != s.Digest {
		t.Fatal("resident catalog digest missing")
	}
}

func TestCatalogRejectsAmbiguousOrUnsafeRegistrations(t *testing.T) {
	primary := fixtureSkill("fixture")
	for name, mutate := range map[string]func(*Skill){
		"duplicate":                         func(s *Skill) { s.ID = primary.ID },
		"duplicate ID with another version": func(s *Skill) { s.ID = primary.ID; s.Version = "2.0.0" },
		"path":                              func(s *Skill) { s.ID = "other/../id" },
		"version":                           func(s *Skill) { s.Version = "1?x" },
		"empty":                             func(s *Skill) { s.Guide = "" },
		"foreground":                        func(s *Skill) { s.RequiresForeground = true },
		"unknown effect":                    func(s *Skill) { s.Effects = []string{"other"} },
		"operation":                         func(s *Skill) { s.Operations["read/more"] = s.Operations["read"] },
		"missing implementation":            func(s *Skill) { s.Operations["read"] = Operation{} },
		"oversize":                          func(s *Skill) { s.Guide = strings.Repeat("x", maxBundleBytes) },
	} {
		t.Run(name, func(t *testing.T) {
			extra := fixtureSkill("second")
			mutate(&extra)
			if server, err := New(primary, [32]byte{}, nil, extra); server != nil || err == nil {
				t.Fatal("invalid registration accepted")
			}
		})
	}
}

func TestCatalogDigestTracksGuideNotRegistrationOrder(t *testing.T) {
	primary, left, right := fixtureSkill("primary"), fixtureSkill("left"), fixtureSkill("right")
	pin := func(extras ...Skill) string {
		s, err := New(primary, [32]byte{}, nil, extras...)
		if err != nil {
			t.Fatal(err)
		}
		return s.Digest
	}
	before := pin(left, right)
	if before != pin(right, left) {
		t.Fatal("registration order changed release identity")
	}
	right.Guide += " changed"
	if before == pin(left, right) {
		t.Fatal("unrelated guide changed without changing catalog digest")
	}
}
