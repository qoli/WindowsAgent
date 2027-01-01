package realtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/qoli/WindowsAgent/internal/journalstore"
)

func TestJournalContinuations(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", base)
	options := journalstore.Options{Name: "整理倉庫珠寶"}
	var root, prev string
	for i, step := range []struct {
		reason string
		round  int
		end    string
	}{
		{"", 0, "handoff"}, {"handoff", 1, "halt"}, {"halt", 1, "model_done"}, {"model_done", 1, "handoff"}, {"handoff", 2, "halt"},
	} {
		alias := filepath.Join(base, fmt.Sprintf("run%d", i))
		j, err := NewTaskJournal(alias, options)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			root = j.ID()
		}
		options = journalstore.Options{ParentJournalID: j.ID()}
		if _, _, err := options.Resolve(); !errors.Is(err, journalstore.ErrTaskLink) {
			t.Fatal("accepted open journal", err)
		}
		if err := j.document("assessment.json", Assessment{End: step.end}); err != nil {
			t.Fatal(err)
		}
		if err := j.Close(); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(alias, "journal.json"))
		if err != nil {
			t.Fatal(err)
		}
		var m journalstore.Metadata
		if err = json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		want := journalstore.Task{TaskID: root, EpisodeIndex: i + 1, HandoffRound: step.round, ParentJournalID: prev, ContinuationReason: step.reason}
		if m.Task != want || m.Name != "整理倉庫珠寶" || m.ID != j.ID() {
			t.Fatalf("got %+v want %+v", m, want)
		}
		prev = j.ID()
		if err := os.Remove(alias); err != nil {
			t.Fatal(err)
		}
	}
}

func TestJournalTaskInvalid(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", base)
	j, err := NewJournal(filepath.Join(base, "run1"))
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	for _, o := range []journalstore.Options{{Name: "  "}, {Name: "a\nb"}, {ParentJournalID: "../run"}, {Name: "changed", ParentJournalID: j.ID()}, {ParentJournalID: j.ID()}} {
		if _, _, err := o.Resolve(); !errors.Is(err, journalstore.ErrTaskLink) {
			t.Fatal(o, err)
		}
	}
	if err := j.document("assessment.json", Assessment{End: "handoff"}); err != nil {
		t.Fatal(err)
	}
	legacy := j.meta
	legacy.Task = journalstore.Task{}
	if err := j.document("journal.json", legacy); err != nil {
		t.Fatal(err)
	}
	name, task, err := (journalstore.Options{ParentJournalID: j.ID()}).Resolve()
	if err != nil || name != "run1" || task.TaskID != j.ID() || task.HandoffRound != 1 {
		t.Fatal(name, task, err)
	}
}
