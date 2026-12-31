package main

import (
	"bufio"
	"crypto/sha256"
	"fmt"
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
	s.Config.Handler = handler(s.Listener.Addr().String(), "/private", []episode{e})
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
