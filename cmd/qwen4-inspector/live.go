package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/qoli/WindowsAgent/internal/episodelive"
)

// Keep IDs stable while the browser follows a different run or replays one.
type library struct {
	sync.RWMutex
	items []episode
}
type status struct {
	Latest int  `json:"latest"`
	Active int  `json:"active"`
	Count  int  `json:"count"`
	Failed bool `json:"failed"`
}

func (lib *library) current() status {
	paths, err := episodelive.Active()
	s := status{Latest: -1, Failed: err != nil}
	lib.Lock()
	defer lib.Unlock()
	active := map[string]bool{}
	for _, path := range paths {
		dir, err := filepath.EvalSymlinks(path)
		if err != nil {
			continue
		}
		if _, err = os.Lstat(filepath.Join(dir, "assessment.json")); !os.IsNotExist(err) {
			continue
		}
		active[dir] = true
		found := false
		for _, e := range lib.items {
			if e.dir == dir {
				found = true
				break
			}
		}
		if !found {
			if e, err := load(dir); err == nil {
				lib.items = append(lib.items, e)
			}
		}
	}
	for i, e := range lib.items {
		if active[e.dir] {
			s.Active++
		}
		if s.Latest < 0 || active[e.dir] && !active[lib.items[s.Latest].dir] ||
			active[e.dir] == active[lib.items[s.Latest].dir] && e.start.After(lib.items[s.Latest].start) {
			s.Latest = i
		}
	}
	s.Count = len(lib.items)
	return s
}

func (lib *library) live(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(lib.current())
}

// Find the most recent historical run on first launch, without serving
// every private manifest. The runner can announce outputs anywhere.
func recent() (episode, bool) {
	var latest episode
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return latest, false
		}
		base = filepath.Join(home, ".local", "state")
	}
	if !filepath.IsAbs(base) {
		return latest, false
	}
	root := filepath.Join(base, "windowsagent")
	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if d.Name() == "pixels" || d.Name() == "cache" || d.Name() == "gocache" {
			return filepath.SkipDir
		}
		if st, err := os.Lstat(filepath.Join(path, "events.jsonl")); err == nil && st.Mode().IsRegular() {
			if e, err := load(path); err == nil {
				if e.start.After(latest.start) {
					latest = e
				}
				return filepath.SkipDir
			}
		}
		return nil
	})
	return latest, !latest.start.IsZero()
}
