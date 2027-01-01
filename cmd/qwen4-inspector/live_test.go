package main

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/episodelive"
	"github.com/qoli/WindowsAgent/internal/realtime"
)

func TestDiscoverActiveAndReturnToHistory(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", base)
	makeEpisode := func(name string, day int) string {
		dir := filepath.Join(base, "windowsagent", name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for key, data := range map[string]string{"events.jsonl": "", "manifest.json": fmt.Sprintf(`{"start":"2026-01-%02dT00:00:00Z","protocol":"windowsagent-realtime-episode-v1","configuration":{"task":{"guide":"go"}}}`, day)} {
			if err := os.WriteFile(filepath.Join(dir, key), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	var lib library
	if s := lib.current(); s.Latest != -1 || s.Active != 0 || s.Failed {
		t.Fatal(s)
	}
	a := makeEpisode("a", 1)
	end, err := episodelive.Announce(a)
	if err != nil {
		t.Fatal(err)
	}
	if s := lib.current(); s.Latest != 0 || s.Active != 1 {
		t.Fatal(s)
	}
	end()
	if s := lib.current(); s.Latest != 0 || s.Active != 0 {
		t.Fatal(s)
	}
	b := makeEpisode("b", 2)
	end, err = episodelive.Announce(b)
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	if s := lib.current(); s.Latest != 1 || s.Active != 1 || s.Count != 2 {
		t.Fatal(s)
	}
	lib.scanHistory()
	if s := lib.current(); s.Count != 2 || s.Latest != 1 {
		t.Fatal(s)
	}
	if err := os.WriteFile(filepath.Join(b, "assessment.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if s := lib.current(); s.Active != 0 || s.Latest != 1 {
		t.Fatal(s)
	}
	path := filepath.Join(base, "windowsagent", "Core", "state", "realtime-active", "runner-999")
	if err := os.WriteFile(path, []byte(a), 0600); err != nil {
		t.Fatal(err)
	}
	if s := lib.current(); s.Active != 1 || s.Latest != 0 {
		t.Fatal(s)
	}
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if s := lib.current(); s.Active != 0 || s.Latest != 1 {
		t.Fatal(s)
	}
}

func TestJournalDiscoveryAndHistoricalReplay(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", base)
	var lib library
	makeRun := func(name string, day int) *realtime.Journal {
		parent := filepath.Join(base, "windowsagent", "Tools", "synthetic", "data", name)
		if err := os.MkdirAll(parent, 0700); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(parent, "go")
		j, err := realtime.NewJournal(dir)
		if err != nil {
			t.Fatal(err)
		}
		data := fmt.Sprintf(`{"start":"2026-01-%02dT00:00:00Z","protocol":"windowsagent-realtime-episode-v1","configuration":{"task":{"guide":"fixture"}}}`, day)
		if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return j
	}
	a, b := makeRun("first", 1), makeRun("second", 2)
	if s := lib.current(); s.Active != 2 || s.Count != 2 || lib.items[s.Latest].Name != "second" {
		t.Fatal(s)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if s := lib.current(); s.Active != 1 || lib.items[s.Latest].Name != "second" {
		t.Fatal(s)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	var restart library
	restart.scanHistory()
	if s := restart.current(); s.Active != 0 || s.Count != 2 || s.Latest != 1 {
		t.Fatal(s)
	}
	older := makeRun("older", 1)
	if err := older.Close(); err != nil {
		t.Fatal(err)
	}
	restart.scanHistory()
	restart.scanHistory()
	if s := restart.current(); s.Count != 3 || s.Latest != 1 || restart.items[2].Name != "older" {
		t.Fatal(s)
	}
}

func TestCallerCleanupAndRestart(t *testing.T) {
	// Use an ephemeral caller, with the same durable store as any other producer.
	var id, root string
	t.Run("producer", func(t *testing.T) {
		alias := filepath.Join(t.TempDir(), "episode")
		j, err := realtime.NewJournal(alias)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := j.Close(); err != nil {
				t.Error(err)
			}
		}()
		id = j.ID()
		root, err = filepath.EvalSymlinks(alias)
		if err != nil || filepath.Base(root) != id {
			t.Fatal(root, err)
		}
		if err = j.Record("fixture", map[string]string{"status": "recorded"}); err != nil {
			t.Fatal(err)
		}
	})
	e, err := load(root)
	if err != nil || e.Journal == nil || e.Journal.ID != id || e.Journal.Closed == nil || !e.Incomplete {
		t.Fatal("missing pre-manifest evidence", err)
	}
	var restart library
	restart.scanHistory()
	w := httptest.NewRecorder()
	restart.handler("example.test", "/view").ServeHTTP(w, httptest.NewRequest("GET", "http://example.test/view/episode/"+id+"/events", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"recorded"`) || !strings.Contains(w.Body.String(), "event: closed") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestExpiredLegacySlot(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", base)
	var lib library
	for _, name := range []string{"first", "second"} {
		dir := filepath.Join(base, "windowsagent", name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		lib.items = append(lib.items, episode{Name: name, dir: dir, start: time.Now()})
	}
	if err := os.Remove(filepath.Join(lib.items[1].dir, "events.jsonl")); err != nil {
		t.Fatal(err)
	}
	lib.scanHistory()
	if s := lib.current(); s.Latest != 0 || !lib.items[1].Missing || s.Revision == 0 {
		t.Fatal(s)
	}
}
