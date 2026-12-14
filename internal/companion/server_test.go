package companion

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/rules"
)

const (
	base     = "/v1/skills/Game.exe"
	entry    = base + "/example/SKILL.md"
	download = base + "/example.zip"
	guide    = "---\nname: example\ndescription: Read evidence.\n---\nInstructions\n"
)

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) (*rules.Store, string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "Game.exe")
	write(t, filepath.Join(dir, "rule.json"), `{"schemaVersion":6,"description":"Game","skills":["Skills/example"],"runtimeProfiles":{},"actions":{},"ephemeralActionSequence":{"allowedActions":[]},"registrations":{}}`)
	write(t, filepath.Join(dir, "AGENTS.md"), "test")
	write(t, filepath.Join(dir, "Skills", "example", "SKILL.md"), guide)
	write(t, filepath.Join(dir, "Skills", "example", "references", "a.txt"), "v1")
	write(t, filepath.Join(dir, "Skills", "unlisted", "SKILL.md"), "private")
	store, err := rules.New(root)
	if err != nil {
		t.Fatal(err)
	}
	return store, dir
}

func get(handler http.Handler, path, match string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.RemoteAddr = "100.64.1.2:1234"
	if match != "" {
		r.Header.Set("If-Match", match)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func TestIndependentDiscoveryAndDownloads(t *testing.T) {
	store, dir := fixture(t)
	h := New(store)
	captured, err := store.ResolveCapture("GAME.EXE")
	if err != nil || len(captured.Skills) != 1 {
		t.Fatalf("capture %v %+v", err, captured)
	}
	var catalog Catalog
	w := get(h, "/v1/skills", "")
	if err = json.Unmarshal(w.Body.Bytes(), &catalog); err != nil || len(catalog.Rules) != 1 ||
		len(catalog.Rules[0].Skills) != 1 || catalog.Rules[0].Skills[0] != captured.Skills[0] {
		t.Fatalf("catalog %s", w.Body)
	}
	e := captured.Skills[0]
	if e.Entry != entry || e.Download != download {
		t.Fatal(e)
	}
	match := `"` + e.SHA256 + `"`
	zip := get(h, download, match)
	if zip.Code != 200 || zip.Header().Get("ETag") != match || fmt.Sprintf("%x", sha256.Sum256(zip.Body.Bytes())) != e.SHA256 || bytes.Contains(zip.Body.Bytes(), []byte("private")) {
		t.Fatal("incorrect ZIP")
	}
	if w := get(h, entry, match); w.Code != 200 || w.Body.String() != guide {
		t.Fatal(w.Body)
	}
	script := filepath.Join(dir, "Skills", "example", "references", "a.txt")
	write(t, script, "v2")
	if w := get(h, download, match); w.Code != 412 {
		t.Fatalf("stale download %d", w.Code)
	}
	if w := get(h, base+"/example/references/a.txt", ""); w.Body.String() != "v2" || w.Header().Get("X-Skill-SHA256") == e.SHA256 {
		t.Fatal("old file served")
	}
	write(t, filepath.Join(dir, "Skills", "example", "SKILL.md"), "broken")
	if w := get(h, base, ""); w.Code != 503 || strings.Contains(w.Body.String(), dir) {
		t.Fatal("invalid catalog published or leaked private path")
	}
	write(t, filepath.Join(dir, "Skills", "example", "SKILL.md"), strings.Replace(guide, "Read", "Review", 1))
	if w := get(h, base, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Review evidence.") {
		t.Fatal("new description unavailable")
	}
	rule := filepath.Join(dir, "rule.json")
	b, err := os.ReadFile(rule)
	if err != nil {
		t.Fatal(err)
	}
	write(t, rule, strings.Replace(string(b), `["Skills/example"]`, "[]", 1))
	if get(h, entry, "").Code != 404 || get(h, download, "").Code != 404 {
		t.Fatal("withdrawn Skill available")
	}
}

func TestOnlyPublishedFiles(t *testing.T) {
	store, _ := fixture(t)
	h := New(store)
	for _, path := range []string{
		"/v1/account/status", "/v1/companion", "/v1/skills/game.exe", "/v1/skills/other.exe", base + "/unlisted.zip", base + "/unlisted/SKILL.md",
		base + "/example/../rule.json", base + "/example/%2e%2e/AGENTS.md", base + "/example/%2Fetc", base + "/example/%5csecret", base + "/example/./SKILL.md",
		entry + "?file=foo", base + "/example/references", base + "/example//SKILL.md", base + "/example/versions/1.0.0/operations/test", base + "/example/skill.md",
	} {
		w := get(h, path, "")
		if w.Code != 404 && w.Code != 400 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	for _, tc := range []struct {
		method, addr string
		code         int
	}{
		{"GET", "203.0.113.1:80", 403}, {"GET", "127.0.0.1:80", 200}, {"GET", "[::1]:80", 200}, {"GET", "[fd00::1]:80", 200},
		{"GET", "192.168.2.1:80", 200}, {"POST", "127.0.0.1:80", 405}, {"PUT", "127.0.0.1:80", 405}, {"DELETE", "127.0.0.1:80", 405},
	} {
		r := httptest.NewRequest(tc.method, entry, nil)
		r.RemoteAddr = tc.addr
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Errorf("%+v: %d", tc, w.Code)
		}
	}
}

func TestDirectHTTPAndReadiness(t *testing.T) {
	store, dir := fixture(t)
	if err := Serve(context.Background(), "127.0.0.1:0", "0.0.0.0:8796", New(store)); err == nil {
		t.Fatal("accepted remote readiness")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	public, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	local, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- serve(ctx, public, local, New(store)) }()
	client := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	request := func(origin, path string, code int, want string) {
		t.Helper()
		resp, err := client.Get(origin + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != code || !strings.Contains(string(data), want) {
			t.Fatalf("%s status %d %s", path, resp.StatusCode, data)
		}
	}
	origin := "http://" + public.Addr().String()
	monitor := "http://" + local.Addr().String()
	request(monitor, "/healthz", 200, `"ok"`)
	request(monitor, entry, 404, "")
	request(origin, entry, 200, guide)
	request(origin, download, 200, "example/SKILL.md")
	write(t, filepath.Join(dir, "Skills", "example", "SKILL.md"), "invalid")
	request(origin, entry, 503, "SKILL_PUBLICATION_INVALID")
	request(monitor, "/healthz", 200, `"ok"`)
	cancel()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}
