package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/Rules/PathOfExileSteam.exe/Tools/navigation/feed"
	"golang.org/x/net/websocket"
)

func TestPublisherAndReader(t *testing.T) {
	key := bytes.Repeat([]byte{3}, 32)
	v := newViewer(key)
	s := httptest.NewServer(v.routes(t.TempDir(), filepath.Join(t.TempDir(), "campaign.json")))
	defer s.Close()
	post := func(b []byte, sig string, want int) {
		req, _ := http.NewRequest("POST", s.URL+"/api/feed", bytes.NewReader(b))
		req.Header.Set("X-Map-Signature", sig)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("feed got %d, want %d", resp.StatusCode, want)
		}
	}
	f := feed.Frame{Version: feed.Version, Status: "live", Area: "G1_2", Player: &feed.Point{100, 102}, At: time.Now().UnixMilli()}
	b, _ := json.Marshal(f)
	post(b, "", 403)
	post(b, feed.Signature([]byte("wrong"), b), 403)
	invalid := append([]byte(`{"unapproved":true,`), b[1:]...)
	post(invalid, feed.Signature(key, invalid), 400)
	f.At -= 11000
	old, _ := json.Marshal(f)
	post(old, feed.Signature(key, old), 409)
	wsURL := "ws" + strings.TrimPrefix(s.URL, "http") + "/api/live"
	if c, err := websocket.Dial(wsURL, "", "http://unrelated.test"); err == nil {
		c.Close()
		t.Fatal("cross-origin request was accepted")
	}
	client, err := websocket.Dial(wsURL, "", s.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(3 * time.Second))
	receive := func(status string) {
		var got feed.Frame
		if err := websocket.JSON.Receive(client, &got); err != nil || got.Status != status {
			t.Fatalf("read %v, error %v", got, err)
		}
	}
	receive("offline")
	post(b, feed.Signature(key, b), 204)
	receive("live")
	post(b, feed.Signature(key, b), 409)
	resp, err := http.Get(s.URL + "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !bytes.Equal(data, b) {
		t.Fatal("latest changed")
	}
	v.mu.Lock()
	v.at = time.Now().Add(-6 * time.Second).UnixMilli()
	v.mu.Unlock()
	data, _ = v.snapshot()
	if !bytes.Contains(data, []byte("offline")) || bytes.Contains(data, []byte("player")) {
		t.Fatal("stale position")
	}
}

func TestPrivateSurface(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "key"), []byte("producer secret"), 0600); err != nil {
		t.Fatal(err)
	}
	h := newViewer(nil).routes(dir, filepath.Join(dir, "campaign.json"))
	for _, c := range []struct {
		ip, url string
		want    int
	}{
		{"203.0.113.123:4567", "/api/state", 403},
		{"192.168.1.1:4567", "/api/state", 200},
		{"127.0.0.1:1234", "/decoder/key", 404},
		{"127.0.0.1:1234", "/assets/key", 404},
		{"127.0.0.1:1234", "/v1/actions/invoke", 404},
		{"127.0.0.1:1234", "/key", 404},
		{"127.0.0.1:1234", "/api/feed", 405},
	} {
		r := httptest.NewRequest("GET", c.url, nil)
		r.RemoteAddr = c.ip
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want || strings.Contains(w.Body.String(), "producer secret") {
			t.Errorf("route %s: %d", c.url, w.Code)
		}
	}
}

func TestPublicIndexRefreshRetainsMeasuredView(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "campaign.json")
	v := newViewer(nil)
	v.at = time.Now().UnixMilli()
	v.latest = []byte(`{"status":"hidden","area":"G1_2"}`)
	h := v.routes(dir, name)
	for _, data := range []string{`{"G1_2":{}}`, `{"G1_2":{},"G4_8b":{}}`} {
		if err := os.WriteFile(name+".tmp", []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(name+".tmp", name); err != nil {
			t.Fatal(err)
		}
		for url, want := range map[string]string{"/api/campaign": data, "/api/state": string(v.latest)} {
			r := httptest.NewRequest("GET", url, nil)
			r.RemoteAddr = "127.0.0.1:3456"
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 200 || w.Body.String() != want || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s got %d %q", url, w.Code, w.Body.String())
			}
		}
	}
}
