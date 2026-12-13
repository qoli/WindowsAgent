package companion

import (
	"context"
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

func call(t *testing.T, s *Server, method, path string, status int) []byte {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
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
	a, b := fixtureSkill("z.example"), fixtureSkill("a.example")
	s, err := New(a, map[string]Operation{"status": a.Operations["read"]}, b)
	if err != nil {
		t.Fatal(err)
	}
	delete(a.Operations, "read")
	a.Effects[0] = "changed"
	raw := call(t, s, http.MethodGet, "/v1/skills", 200)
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
		bundle := call(t, s, http.MethodGet, base, 200)
		if digest(bundle) != entry.BundleSHA256 {
			t.Fatal("pin mismatch")
		}
		path := base + "/operations/read"
		data := call(t, s, http.MethodPost, path, 200)
		var reply struct {
			SkillID, Version, RequestID string
			Result                      struct{ Source string }
		}
		if err := json.Unmarshal(data, &reply); err != nil || reply.RequestID == "" || reply.SkillID != entry.ID || reply.Version != entry.Version || reply.Result.Source != entry.ID {
			t.Fatalf("misrouted %s response %s", entry.ID, data)
		}
		for _, invalid := range []string{strings.Replace(path, "1.0.0", "1.0.1", 1), path + "?alias", path + "?", path + "/other", strings.Replace(path, "/read", "/%72ead", 1)} {
			call(t, s, http.MethodPost, invalid, 404)
		}
	}
	status := call(t, s, http.MethodPost, "/v1/account/status", 200)
	if !strings.Contains(string(status), `"skillId":"z.example"`) {
		t.Fatal("the sorted catalog changed account ownership")
	}
	legacy, err := New(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	bundle := call(t, legacy, "GET", "/v1/skills/a.example/versions/1.0.0", 200)
	if legacy.Digest != digest(bundle) {
		t.Fatal("legacy digest contract changed")
	}
}

func TestPublicReadCannotOwnAccount(t *testing.T) {
	account := fixtureSkill("profile")
	public := fixtureSkill("market")
	public.Effects = []string{"public.read"}
	if _, err := New(public, nil, account); err == nil {
		t.Fatal("public skill accepted as account owner")
	}
	s, err := New(account, map[string]Operation{"status": account.Operations["read"]}, public)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(call(t, s, "POST", "/v1/account/status", 200)), `"source":"profile"`) {
		t.Fatal("public skill acquired account route")
	}
	call(t, s, "POST", "/v1/skills/market/versions/1.0.0/operations/read", 200)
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
		"mixed effects":                     func(s *Skill) { s.Effects = []string{"public.read", "account.read"} },
		"operation":                         func(s *Skill) { s.Operations["read/more"] = s.Operations["read"] },
		"missing implementation":            func(s *Skill) { s.Operations["read"] = Operation{} },
		"oversize":                          func(s *Skill) { s.Guide = strings.Repeat("x", maxBundleBytes) },
	} {
		t.Run(name, func(t *testing.T) {
			extra := fixtureSkill("second")
			mutate(&extra)
			if server, err := New(primary, nil, extra); server != nil || err == nil {
				t.Fatal("invalid registration accepted")
			}
		})
	}
}

func TestCatalogDigestTracksGuideNotRegistrationOrder(t *testing.T) {
	primary, left, right := fixtureSkill("primary"), fixtureSkill("left"), fixtureSkill("right")
	pin := func(extras ...Skill) string {
		s, err := New(primary, nil, extras...)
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
