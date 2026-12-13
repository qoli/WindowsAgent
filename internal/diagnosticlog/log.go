// Package diagnosticlog provides bounded local JSON logs for resident
// processes. Each Write is one complete record from slog's JSON handler.
package diagnosticlog

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

const maxFileBytes = 8 << 20

type Writer struct {
	mu          sync.Mutex
	name        string
	file        *os.File
	size, limit int64
	closed      bool
}

func Open(name string) (*Writer, error) {
	return open(name, maxFileBytes)
}

func open(name string, limit int64) (*Writer, error) {
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return nil, err
	}
	w := &Writer{name: name, limit: limit}
	if err := w.reopen(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *Writer) reopen() error {
	f, err := os.OpenFile(w.name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	w.file = f
	w.size = info.Size()
	return nil
}

func (w *Writer) rotate() error {
	err := w.file.Close()
	w.file = nil
	if err != nil {
		return err
	}
	// Preserve the original unbounded log separately on the first upgrade.
	// Never recycle this archive as part of the normal two-file history.
	if w.size > w.limit {
		legacy := w.name + ".pre-rotation"
		if _, err := os.Lstat(legacy); errors.Is(err, os.ErrNotExist) {
			return os.Rename(w.name, legacy)
		} else if err != nil {
			return err
		}
	}
	for _, suffix := range []string{".1", ".2"} {
		info, err := os.Lstat(w.name + suffix)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && !info.Mode().IsRegular() {
			return fmt.Errorf("archive %s is not a regular file", suffix)
		}
	}
	if err := os.Rename(w.name+".1", w.name+".2"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(w.name, w.name+".1")
}

func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	if w.file == nil {
		if err := w.reopen(); err != nil {
			return 0, err
		}
	}
	if w.size > 0 && w.size+int64(len(p)) > w.limit {
		err := w.rotate()
		if openErr := w.reopen(); openErr != nil {
			return 0, errors.Join(err, openErr)
		}
		if err != nil {
			// A reader denying rename sharing must not lose a failure record.
			// Keep appending, expose the error, and retry at the next record.
			n, writeErr := w.file.Write(p)
			w.size += int64(n)
			fmt.Fprintln(os.Stderr, "rotate diagnostic log:", err)
			return n, errors.Join(err, writeErr)
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	if w.file != nil {
		return w.file.Close()
	}
	return nil
}
