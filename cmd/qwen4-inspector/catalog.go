package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const recentLimit = 10
const historyLimit = 25

// Stable across restarts, even when a legacy directory has no journal ID.
func (e episode) key() string {
	if e.Journal != nil {
		return e.Journal.ID
	}
	return fmt.Sprintf("legacy_%x", sha256.Sum256([]byte(e.dir)))
}

type summary struct {
	Key                string    `json:"key"`
	Name               string    `json:"name"`
	Start              time.Time `json:"start"`
	Producer           string    `json:"producer,omitempty"`
	EpisodeIndex       int       `json:"episodeIndex,omitempty"`
	HandoffRound       int       `json:"handoffRound,omitempty"`
	ContinuationReason string    `json:"continuationReason,omitempty"`
}

func (e episode) summary() summary {
	s := summary{Key: e.key(), Name: e.Name, Start: e.start}
	if j := e.Journal; j != nil {
		s.Producer, s.EpisodeIndex, s.HandoffRound, s.ContinuationReason = j.Producer, j.EpisodeIndex, j.HandoffRound, j.ContinuationReason
	}
	return s
}

// Call with the library locked. Reuse ordering and lookups across clients
// until discovery appends entries or refreshes an existing slot.
func (lib *library) ensureIndex() {
	if lib.byKey != nil && lib.indexCount == len(lib.items) && lib.indexRevision == lib.revision {
		return
	}
	lib.byKey = make(map[string]int, len(lib.items))
	lib.newest = lib.newest[:0]
	for i := range lib.items {
		e := &lib.items[i]
		if !e.Missing {
			lib.byKey[e.key()] = i
			lib.newest = append(lib.newest, i)
		}
	}
	sort.SliceStable(lib.newest, func(i, j int) bool {
		return lib.items[lib.newest[i]].start.After(lib.items[lib.newest[j]].start)
	})
	lib.indexCount, lib.indexRevision = len(lib.items), lib.revision
}

func (lib *library) catalog(w http.ResponseWriter, r *http.Request) {
	history := r.URL.Path == "/history"
	limit, offset := recentLimit, 0
	var q string
	if history {
		limit = historyLimit
		q = strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
		if strings.HasPrefix(q, "jr_") {
			q, _, _ = strings.Cut(q, "/")
		}
		if v := r.URL.Query().Get("offset"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				http.Error(w, "invalid offset", 400)
				return
			}
			offset = n
		}
	}
	lib.Lock()
	lib.ensureIndex()
	// Freeze the upper slot while paging so new arrivals cannot shift results.
	bound := len(lib.items)
	if history {
		if n, err := strconv.Atoi(r.URL.Query().Get("bound")); err == nil && n >= 0 && n < bound {
			bound = n
		}
	}
	page := make([]summary, 0, limit)
	total := 0
	for _, i := range lib.newest {
		if i >= bound {
			continue
		}
		e := &lib.items[i]
		if q != "" {
			fields := e.Name + " " + e.key() + " " + e.start.Local().Format("2006-01-02 15:04:05")
			if j := e.Journal; j != nil {
				fields += " " + j.Producer + " " + j.TaskID
			}
			if !strings.Contains(strings.ToLower(fields), q) {
				continue
			}
		}
		if total >= offset && len(page) < limit {
			page = append(page, e.summary())
		}
		total++
		if !history && len(page) == limit {
			break
		}
	}
	lib.Unlock()
	offset = min(total, offset)
	w.Header().Set("Content-Type", "application/json")
	if history {
		json.NewEncoder(w).Encode(map[string]any{"items": page, "total": total, "bound": bound, "offset": offset, "limit": limit})
	} else {
		json.NewEncoder(w).Encode(page)
	}
}
