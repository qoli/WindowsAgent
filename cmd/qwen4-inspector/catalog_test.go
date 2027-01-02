package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCatalogBoundedHistoryAndLazyDetail(t *testing.T) {
	var lib library
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		lib.items = append(lib.items, episode{Name: fmt.Sprintf("run-%02d", i), dir: filepath.Join(dir, fmt.Sprint(i)), start: time.Unix(int64(i), 0), Missing: i == 1})
	}
	h := lib.handler("example.test", "/view")
	get := func(path string, dst any) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://example.test/view/"+path, nil))
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), dst) != nil {
			t.Fatal(path, w.Code, w.Body.String())
		}
		if !strings.HasSuffix(path, "detail") && strings.Contains(w.Body.String(), "manifest") {
			t.Fatal("manifest in listing")
		}
	}
	var recent []summary
	get("catalog", &recent)
	if len(recent) != 10 || recent[0].Name != "run-39" {
		t.Fatal(recent)
	}
	var page struct {
		Items        []summary
		Total, Bound int
	}
	get("history", &page)
	if page.Total != 39 || len(page.Items) != 25 || page.Items[24].Name != "run-15" {
		t.Fatal(page)
	}
	lib.items = append(lib.items, episode{Name: "new", start: time.Now(), dir: dir})
	get(fmt.Sprintf("history?offset=25&bound=%d", page.Bound), &page)
	if len(page.Items) != 14 || page.Items[0].Name != "run-14" {
		t.Fatal(page)
	}
	get("history?q=RUN-02", &page)
	if page.Total != 1 || page.Items[0].Key != lib.items[2].key() {
		t.Fatal(page)
	}
	e := lib.items[2]
	if err := os.Mkdir(e.dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.dir, "manifest.json"), []byte(`{"protocol":"windowsagent-realtime-episode-v1","configuration":{"task":{"guide":"unique guide"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	var detail episode
	get("episode/"+e.key()+"/detail", &detail)
	if !strings.Contains(string(detail.Manifest), "unique guide") {
		t.Fatal("missing detail")
	}
}
