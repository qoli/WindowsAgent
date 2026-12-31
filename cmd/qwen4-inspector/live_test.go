package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/episodelive"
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
	if e, ok := recent(); !ok || e.dir != b {
		t.Fatal(e, ok)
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
