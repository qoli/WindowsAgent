package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidence"
)

// One local report per process generation. Logs and reports never include
// bearer tokens, executable names, frames, paths or manifest contents.
type startupReport struct {
	SchemaVersion int                `json:"schemaVersion"`
	PID           int                `json:"pid"`
	Runtime       string             `json:"runtime"`
	StartedAt     time.Time          `json:"startedAt"`
	Phase         string             `json:"phase"`
	State         string             `json:"state"`
	ElapsedMS     int64              `json:"elapsedMs"`
	PhasesMS      map[string]int64   `json:"phasesMs"`
	Store         evidence.OpenStats `json:"store"`
	start, since  time.Time
	path          string
}

func newStartup(path string, start time.Time) *startupReport {
	return &startupReport{SchemaVersion: 1, PID: os.Getpid(), Runtime: evidence.RuntimeID,
		StartedAt: start.UTC(), State: "starting", Phase: "configuration", PhasesMS: make(map[string]int64),
		start: start, since: start, path: path}
}

func (r *startupReport) advance(next string) {
	now := time.Now()
	r.PhasesMS[r.Phase] = now.Sub(r.since).Milliseconds()
	r.ElapsedMS = now.Sub(r.start).Milliseconds()
	if next == "failed" {
		r.State = "failed"
	} else {
		r.Phase = next
		if next == "listening" {
			r.State = "ready"
		}
	}
	if err := r.publish(); err != nil {
		fmt.Fprintln(os.Stderr, "write evidence startup report:", err)
	}
	r.since = time.Now()
}

func (r *startupReport) publish() error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	dir := filepath.Dir(r.path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".evidence-startup-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(append(data, '\n')); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(name, r.path)
}
