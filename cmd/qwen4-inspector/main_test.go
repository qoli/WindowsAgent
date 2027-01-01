package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadOnlyReplay(t *testing.T) {
	dir := t.TempDir()
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("manifest.json", fmt.Sprintf(`{"protocol":"windowsagent-realtime-episode-v1","guideSha256":"%x","configuration":{"task":{"guide":"問題"}}}`, sha256.Sum256([]byte("問題"))))
	e, err := load(dir)
	if err != nil || !e.Verified {
		t.Fatal(err, e)
	}
	write("events.jsonl", `{"event":"tu`)
	s := httptest.NewUnstartedServer(nil)
	s.Config.Handler = (&library{items: []episode{e}}).handler(s.Listener.Addr().String(), "/private")
	s.Start()
	defer s.Close()
	c := http.Client{Timeout: 4 * time.Second}
	for _, p := range []string{"/catalog", "/private/episode/0/manifest.json", "/private/episode/1/events", "/private/episode/0/STOP"} {
		resp, err := c.Get(s.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 404 {
			t.Fatal(p, resp.StatusCode)
		}
	}
	resp, err := c.Get(s.URL + "/private/episode/0/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	scan := bufio.NewScanner(resp.Body)
	for scan.Scan() && scan.Text() != "event: caughtup" {
		if strings.HasPrefix(scan.Text(), "data:") {
			t.Fatal("partial row exposed")
		}
	}
	f, err := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(f, `rn","data":{"prompt":"測試"}}`)
	f.Close()
	write("assessment.json", "{\n \"end\": \"halt\"\n}")
	var lines []string
	for scan.Scan() {
		if strings.HasPrefix(scan.Text(), "data: ") {
			lines = append(lines, scan.Text())
		}
	}
	if scan.Err() != nil || len(lines) != 3 || !strings.Contains(lines[1], "測試") || lines[2] != `data: {"end":"halt"}` {
		t.Fatal(lines, scan.Err())
	}
}

func TestLANHost(t *testing.T) {
	h := (&library{}).handler("0.0.0.0:8090", "/private")
	for host, want := range map[string]int{"192.168.1.2:8090": 200, "other.example:8090": 404, "192.168.1.2:1234": 404} {
		req := httptest.NewRequest("GET", "http://"+host+"/private/live", nil)
		addr := &net.TCPAddr{IP: net.IPv4(192, 168, 1, 2), Port: 8090}
		req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, addr))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: status %d", host, w.Code)
		}
	}
}

func TestServiceConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "service.json")
	key := strings.Repeat("a", 40)
	for _, tt := range []struct {
		port int
		key  string
		ok   bool
	}{{8080, key, true}, {0, key, false}, {65536, key, false}, {8080, "../", false}} {
		if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"port":%d,"key":%q}`, tt.port, tt.key)), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := readService(path)
		if (err == nil) != tt.ok || tt.ok && (cfg.Port != tt.port || cfg.Key != tt.key) {
			t.Fatal(tt.port, err)
		}
	}
}
