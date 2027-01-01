package journalstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/episodelive"
)

// Task identifies the first journal and the direct predecessor separately.
// Only Astra chooses the name or parent. The store derives both counters.
type Task struct {
	TaskID             string `json:"taskId"`
	EpisodeIndex       int    `json:"episodeIndex"`
	HandoffRound       int    `json:"handoffRound"`
	ParentJournalID    string `json:"parentJournalId,omitempty"`
	ContinuationReason string `json:"continuationReason,omitempty"`
}

type Options struct {
	Name            string
	ParentJournalID string
}

var ErrTaskLink = errors.New("REALTIME_JOURNAL_TASK")

func validName(s string) bool {
	return utf8.ValidString(s) && strings.TrimSpace(s) != "" && !strings.ContainsAny(s, "\u2028\u2029") && strings.IndexFunc(s, unicode.IsControl) < 0
}

// Resolve is read-only so --check can validate the same link as allocation.
func (o Options) Resolve() (string, Task, error) {
	id := o.ParentJournalID
	if id == "" {
		if o.Name != "" && !validName(o.Name) {
			return "", Task{}, fmt.Errorf("%w: invalid task name", ErrTaskLink)
		}
		return strings.TrimSpace(o.Name), Task{EpisodeIndex: 1}, nil
	}
	if o.Name != "" || !idPattern.MatchString(id) {
		return "", Task{}, fmt.Errorf("%w: expected parent journal ID alone", ErrTaskLink)
	}
	root, err := episodelive.StateRoot()
	if err != nil {
		return "", Task{}, err
	}
	day, err := time.Parse("20060102", id[3:11])
	if err != nil {
		return "", Task{}, ErrTaskLink
	}
	dir := (Metadata{ID: id, Created: day}).Canonical(root)
	for p := dir; p != root; p = filepath.Dir(p) {
		if st, err := os.Lstat(p); err != nil || !st.IsDir() {
			return "", Task{}, fmt.Errorf("%w: missing or unsafe parent directory", ErrTaskLink)
		}
	}
	var m Metadata
	if err := readRecord(dir, "journal.json", &m); err != nil {
		return "", Task{}, err
	}
	if !m.Valid(dir) || m.Canonical(root) != dir || m.Closed == nil || m.Closed.IsZero() || !validName(m.Name) {
		return "", Task{}, fmt.Errorf("%w: parent invalid or not closed", ErrTaskLink)
	}
	t := m.Task
	if t == (Task{}) { // v1 journals written before task tracking
		t = Task{TaskID: id, EpisodeIndex: 1}
	}
	if !idPattern.MatchString(t.TaskID) || t.EpisodeIndex < 1 || t.HandoffRound < 0 || t.HandoffRound >= t.EpisodeIndex ||
		(t.EpisodeIndex == 1 && (t.TaskID != id || t.ParentJournalID != "")) ||
		(t.EpisodeIndex > 1 && (t.TaskID == id || !idPattern.MatchString(t.ParentJournalID))) {
		return "", Task{}, fmt.Errorf("%w: inconsistent parent task", ErrTaskLink)
	}
	var result struct {
		End string `json:"end"`
	}
	if err := readRecord(dir, "assessment.json", &result); err != nil {
		return "", Task{}, err
	}
	switch result.End {
	case "handoff":
		t.HandoffRound++
	case "model_done", "halt", "decision_budget", "proof_unknown", "proof_contradicted":
	default:
		return "", Task{}, fmt.Errorf("%w: unknown parent outcome", ErrTaskLink)
	}
	t.EpisodeIndex++
	t.ParentJournalID = id
	t.ContinuationReason = result.End
	return m.Name, t, nil
}

func readRecord(dir, name string, dst any) error {
	path := filepath.Join(dir, name)
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("%w: missing or unsafe %s", ErrTaskLink, name)
	}
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, dst) != nil {
		return fmt.Errorf("%w: unreadable %s", ErrTaskLink, name)
	}
	return nil
}
