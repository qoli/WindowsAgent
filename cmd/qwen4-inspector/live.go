package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/qoli/WindowsAgent/internal/episodelive"
)

// Keep IDs stable while the browser follows a different run or replays one.
type library struct {
	sync.RWMutex
	locatorRoot   string
	items         []episode
	historyFailed bool
	revision      uint64
	indexRevision uint64
	indexCount    int
	byKey         map[string]int
	newest        []int
}
type status struct {
	Revision      uint64 `json:"revision"`
	SelectedState string `json:"selectedState,omitempty"`
	LatestKey     string `json:"latestKey"`
	Latest        int    `json:"latest"`
	Active        int    `json:"active"`
	Count         int    `json:"count"`
	Failed        bool   `json:"failed"`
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
		for i, e := range lib.items {
			if e.dir == dir {
				if e.Incomplete {
					if ready, err := indexEpisode(dir); err == nil && !ready.Incomplete {
						lib.items[i] = ready
						lib.revision++
					}
				}
				found = true
				break
			}
		}
		if !found {
			if e, err := indexEpisode(dir); err == nil {
				lib.items = append(lib.items, e)
			}
		}
	}
	lib.ensureIndex()
	for _, i := range lib.newest {
		if s.Latest < 0 {
			s.Latest = i
		}
		if active[lib.items[i].dir] {
			if s.Active == 0 {
				s.Latest = i
			}
			s.Active++
		}
		if s.Active == len(active) {
			break
		}
	}
	if s.Latest >= 0 {
		s.LatestKey = lib.items[s.Latest].key()
	}
	s.Count = len(lib.items)
	s.Revision = lib.revision
	return s
}

func (lib *library) live(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	s := lib.current()
	if key := r.URL.Query().Get("selected"); key != "" {
		lib.RLock()
		if i, ok := lib.byKey[key]; ok {
			e := lib.items[i]
			s.SelectedState = "ready"
			if e.Incomplete {
				s.SelectedState = "pending"
			}
			if e.Journal != nil && e.Journal.Closed != nil {
				s.SelectedState += "-closed"
			}
		} else if s.Count > 0 {
			s.SelectedState = "missing"
		}
		lib.RUnlock()
	}
	json.NewEncoder(w).Encode(s)
}

// Scan off the request path. Never renumber an episode already used by
// a browser, even if its announcement arrives during the walk.
func (lib *library) scanHistory() { lib.scan(false) }
func (lib *library) scanRecent()  { lib.scan(true) }

func (lib *library) scan(recent bool) {
	lib.RLock()
	snapshot := append([]episode(nil), lib.items...)
	known := make(map[string]bool, len(lib.items))
	for _, e := range lib.items {
		known[e.dir] = true
	}
	lib.RUnlock()
	// Preserve numeric slots for old clients. Refresh metadata in place when
	// a manifest arrives, a journal closes, or a legacy directory disappears.
	var found []episode
	updates := make(map[int]episode)
	refreshFailed := false
	for i, old := range snapshot {
		if recent && (old.Journal == nil || old.Journal.Closed != nil || old.Missing) {
			continue
		}
		st, err := os.Lstat(filepath.Join(old.dir, "events.jsonl"))
		if os.IsNotExist(err) {
			if !old.Missing {
				old.Missing = true
				updates[i] = old
			}
			continue
		}
		if err != nil || !st.Mode().IsRegular() {
			refreshFailed = true
			continue
		}
		if old.Missing || old.Journal != nil && old.Journal.Closed == nil {
			next, err := indexEpisode(old.dir)
			if err != nil {
				refreshFailed = true
				continue
			}
			if old.Missing || old.Incomplete != next.Incomplete || next.Journal != nil && next.Journal.Closed != nil {
				updates[i] = next
			}
		}
	}
	root, err := episodelive.StateRoot()
	failed := err != nil
	if err == nil {
		scanRoot := root
		if recent {
			scanRoot = filepath.Join(root, "Core", "data", "realtime-journals", time.Now().UTC().Format("2006/01/02"))
		}
		err = filepath.WalkDir(scanRoot, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				if !os.IsNotExist(err) {
					failed = true
				}
				return nil
			}
			if d.IsDir() {
				if recent && known[path] {
					return filepath.SkipDir
				}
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
			if e, err := indexEpisode(dir); err == nil && e.dir == dir {
				if e.Journal != nil && e.Journal.Canonical(root) != dir {
					if _, err := os.Lstat(filepath.Join(e.Journal.Canonical(root), "events.jsonl")); err == nil {
						return nil
					}
				}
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
	lib.historyFailed = failed || refreshFailed || err != nil
	for i, e := range updates {
		if e.Incomplete && !lib.items[i].Incomplete && !e.Missing {
			continue
		}
		lib.items[i] = e
		lib.revision++
	}
	for _, e := range lib.items {
		known[e.dir] = true
	}
	for _, e := range found {
		if !known[e.dir] {
			lib.items = append(lib.items, e)
		}
	}
}
