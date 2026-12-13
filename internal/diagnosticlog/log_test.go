package diagnosticlog

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRotationRetainsHistoryAndWholeRecords(t *testing.T) {
	name := filepath.Join(t.TempDir(), "test.jsonl")
	if err := os.WriteFile(name, []byte("old unbounded log\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"a\n", "b\n", "c\n", "d\n", "e\n", "f\n", "g\n"} {
		w, err := open(name, 4)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := w.Write([]byte(p)); n != len(p) || err != nil {
			t.Fatalf("write %d %v", n, err)
		}
		if err = w.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(p)); !errors.Is(err, os.ErrClosed) {
			t.Fatal(err)
		}
	}
	for suffix, want := range map[string]string{"": "g\n", ".1": "e\nf\n", ".2": "c\nd\n", ".pre-rotation": "old unbounded log\n"} {
		data, err := os.ReadFile(name + suffix)
		if err != nil || string(data) != want {
			t.Fatalf("rotation %s=%q err=%v", suffix, data, err)
		}
	}
}

func TestRotationDoesNotMoveDirectoryOrDropRecord(t *testing.T) {
	name := filepath.Join(t.TempDir(), "test.jsonl")
	if err := os.Mkdir(name+".1", 0700); err != nil {
		t.Fatal(err)
	}
	w, err := open(name, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if _, err = w.Write([]byte("a\n")); err != nil {
		t.Fatal(err)
	}
	if n, err := w.Write([]byte("b\n")); err == nil || n != 2 {
		t.Fatalf("blocked rotate n=%d err=%v", n, err)
	}
	data, err := os.ReadFile(name)
	if err != nil || string(data) != "a\nb\n" {
		t.Fatal("record lost", err)
	}
	if err = os.Remove(name + ".1"); err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write([]byte("c\n")); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(name)
	if err != nil || string(data) != "c\n" {
		t.Fatal("rotation did not resume", err)
	}
}
