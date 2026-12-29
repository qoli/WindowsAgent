package intent

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/rulefs"
)

// The race between a local cancel and Desktop delivery is decided by a
// single rename of the same waiting file on the same Windows volume.
// Reading the queue snapshot alone never authorizes a send.
const (
	HoldToCancel = 800 * time.Millisecond
	waiting      = "waiting"
	dispatching  = "dispatching"
	answering    = "answering"
	cancelled    = "cancelled"
	finished     = "done"
)

type queueFile struct {
	Version  int               `json:"version"`
	Revision string            `json:"revision"`
	Index    string            `json:"index"`
	States   map[string]string `json:"states"`
}

type QueueStatus struct {
	Revision    string `json:"revision"`
	Waiting     int    `json:"waiting"`
	Frames      int    `json:"frames"`
	Dispatching int    `json:"dispatching"`
	Answering   int    `json:"answering"`
	Cancelled   int    `json:"cancelled"`
}

type queue struct {
	dir      string
	index    Index
	snapshot queueFile
}

func newQueue(dir string) (*queue, error) {
	if _, err := rulefs.EnsureDir(dir, "queue"); err != nil {
		return nil, err
	}
	q := &queue{dir: dir}
	if err := q.refresh(true); err != nil {
		return nil, err
	}
	return q, nil
}

func (q *queue) marker(id, state string) string {
	return filepath.Join(q.dir, "queue", id+"."+state)
}

func (q *queue) refresh(reload bool) error {
	if reload {
		var i Index
		if err := rulefs.ReadJSON(filepath.Join(q.dir, "index.json"), 256<<10, &i); err != nil {
			return err
		}
		if err := i.validate(); err != nil {
			return err
		}
		q.index = i
	}
	files, err := os.ReadDir(filepath.Join(q.dir, "queue"))
	if err != nil {
		return err
	}
	valid := make(map[string]bool)
	for _, b := range q.index.Batches {
		if b.State == "ready" || b.State == "open" {
			valid[b.ID] = true
		}
	}
	states := make(map[string]string)
	for _, f := range files {
		id, state, ok := strings.Cut(f.Name(), ".")
		if !ok || !validID(id) || !f.Type().IsRegular() {
			continue
		}
		switch state {
		case waiting, dispatching, answering, finished, cancelled:
		default:
			continue
		}
		if !valid[id] {
			if reload {
				if err := os.Remove(q.marker(id, state)); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
			continue
		}
		if _, duplicate := states[id]; duplicate {
			return errors.New("inconsistent queue markers")
		}
		states[id] = state
	}
	for id := range valid {
		if _, ok := states[id]; ok {
			continue
		}
		// Never recreate a marker during a concurrent reservation or a scan.
		if !reload || q.snapshot.States[id] != "" {
			return errors.New("missing queue marker")
		}
		marker, err := os.OpenFile(q.marker(id, waiting), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		if err := marker.Close(); err != nil {
			return err
		}
		states[id] = waiting
	}
	if q.snapshot.Index == q.index.Revision && maps.Equal(q.snapshot.States, states) {
		return nil
	}
	file := queueFile{Version: Version, Revision: newID(), Index: q.index.Revision, States: states}
	if err := publishJSON(filepath.Join(q.dir, "queue.json"), file); err != nil {
		return err
	}
	q.snapshot = file
	return nil
}
func (q *queue) summary(ps Profiles) (QueueStatus, []Batch) {
	totals := QueueStatus{Revision: q.snapshot.Revision}
	var pending []Batch
	for _, b := range q.index.Batches {
		if _, ok := ps.bound(b.Route, b.Rule.ID); !ok {
			continue
		}
		switch q.snapshot.States[b.ID] {
		case waiting:
			totals.Waiting++
			totals.Frames += len(b.Frames)
			pending = append(pending, b)
		case answering:
			totals.Answering++
		case dispatching:
			totals.Dispatching++
		case cancelled:
			totals.Cancelled++
		}
	}
	return totals, pending
}

func (q *queue) cancel(ps Profiles, only string) (batches, frames int, err error) {
	if err = q.refresh(true); err != nil {
		return
	}
	_, pending := q.summary(ps)
	for _, b := range pending {
		if only != "" && only != b.ID {
			continue
		}
		err = os.Rename(q.marker(b.ID, waiting), q.marker(b.ID, cancelled))
		if errors.Is(err, os.ErrNotExist) {
			err = nil
			continue
		} // The in-process forwarder already claimed this batch.
		if err != nil {
			break
		}
		batches++
		frames += len(b.Frames)
	}
	return batches, frames, errors.Join(err, q.refresh(false))
}

func (q *queue) latest(ps Profiles, serial uint64) (Notice, bool) {
	for i := len(q.index.Batches) - 1; i >= 0; i-- {
		b := q.index.Batches[i]
		if q.snapshot.States[b.ID] == cancelled {
			continue
		}
		p, ok := ps.bound(b.Route, b.Rule.ID)
		if !ok || b.State != "ready" {
			return Notice{}, false
		}
		return Notice{State: "ready", Batch: b.ID, Count: len(b.Frames), Revision: q.index.Revision, frame: b.Frames[len(b.Frames)-1], rule: b.Rule, press: Press{Serial: serial, Profile: p}}, true
	}
	return Notice{}, false
}

func (s QueueStatus) label() string {
	parts := []string{fmt.Sprintf("等待 %d 批 · %d 張", s.Waiting, s.Frames)}
	if s.Dispatching > 0 {
		parts = append(parts, fmt.Sprintf("傳送中 %d", s.Dispatching))
	}
	if s.Answering > 0 {
		parts = append(parts, fmt.Sprintf("回答中 %d", s.Answering))
	}
	return strings.Join(parts, "    ")
}
