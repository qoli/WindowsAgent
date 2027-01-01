package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/qoli/WindowsAgent/internal/episodelive"
)

// Keep IDs stable while the browser follows a different run or replays one.
type library struct {
	sync.RWMutex
	items         []episode
	historyFailed bool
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
	s.Failed = s.Failed || lib.historyFailed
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

// Scan off the request path. Never renumber an episode already used by
// a browser, even if its announcement arrives during the walk.
func (lib *library) scanHistory() {
	lib.RLock()
	known := make(map[string]bool, len(lib.items))
	for _, e := range lib.items {
		known[e.dir] = true
	}
	lib.RUnlock()
	var found []episode
	root, err := episodelive.StateRoot()
	failed := err != nil
	if err == nil {
		err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				if !os.IsNotExist(err) {
					failed = true
				}
				return nil
			}
			if d.IsDir() {
				switch d.Name() {
				case "pixels", "cache", "gocache", ".git":
					return filepath.SkipDir
				}
				return nil
			}
			if d.Name() != "events.jsonl" || !d.Type().IsRegular() {
				return nil
			}
			dir := filepath.Dir(path)
			if known[dir] {
				return nil
			}
			if e, err := load(dir); err == nil && e.dir == dir {
				found = append(found, e)
			} else if os.IsPermission(err) {
				failed = true
			}
			return nil
		})
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].start.Before(found[j].start) })
	lib.Lock()
	defer lib.Unlock()
	lib.historyFailed = failed || err != nil
	for _, e := range lib.items {
		known[e.dir] = true
	}
	for _, e := range found {
		if !known[e.dir] {
			lib.items = append(lib.items, e)
		}
	}
}
