// Package episodelive publishes private, short-lived runner presence.
// The inspector never needs an input capability or a recorder connection.
package episodelive

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const beat = 2 * time.Second

// StateRoot returns the validated private WindowsAgent state directory.
func StateRoot() (string, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "state")
	}
	if !filepath.IsAbs(base) || filepath.Clean(base) != base {
		return "", os.ErrInvalid
	}
	// A private task workspace may redirect XDG for its own scratch files.
	// Keep both evidence and announcements with the enclosing Harness.
	dir := filepath.Join(base, "windowsagent")
	for p := base; p != filepath.Dir(p); p = filepath.Dir(p) {
		if filepath.Base(p) != "tmp" {
			continue
		}
		owner := filepath.Dir(p)
		enclosing := filepath.Dir(owner)
		if filepath.Base(owner) != "Core" {
			switch filepath.Base(enclosing) {
			case "Apps", "Rules", "Tools":
				enclosing = filepath.Dir(enclosing)
			default:
				continue
			}
		}
		if filepath.Base(enclosing) == "windowsagent" {
			dir = enclosing
		}
	}
	for p := filepath.Join(dir, "Core", "state", "realtime-active"); ; p = filepath.Dir(p) {
		if _, err := os.Lstat(filepath.Join(p, ".git")); !os.IsNotExist(err) {
			return "", os.ErrPermission
		}
		if st, err := os.Lstat(p); err == nil && !st.IsDir() {
			return "", os.ErrPermission
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	return dir, nil
}

func directory() (string, error) {
	root, err := StateRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "Core", "state", "realtime-active"), nil
}

// Announce never blocks the episode on a viewer. Atomic publication keeps
// partial paths invisible. A stale heartbeat bounds crash recovery.
func Announce(path string) (func(), error) {
	dir, err := directory()
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(path)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return nil, errors.Join(err, closeErr)
	}
	// Several journals may share a single host process.
	name := filepath.Join(dir, "runner-"+strings.TrimPrefix(filepath.Base(f.Name()), ".pending-"))
	if err = os.Rename(f.Name(), name); err != nil {
		return nil, err
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(beat)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-ticker.C:
				if err := os.Chtimes(name, now, now); err != nil {
					fmt.Fprintln(os.Stderr, "Inspector heartbeat:", err)
					return
				}
			}
		}
	}()
	return func() {
		close(stop)
		<-done
		if err := os.Remove(name); err != nil {
			fmt.Fprintln(os.Stderr, "Inspector cleanup:", err)
		}
	}, nil
}

func Active() ([]string, error) {
	dir, err := directory()
	if err != nil {
		return nil, err
	}
	files, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range files {
		if !strings.HasPrefix(entry.Name(), "runner-") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 16384 || time.Since(info.ModTime()) > 4*beat {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err == nil && filepath.IsAbs(string(data)) {
			paths = append(paths, string(data))
		}
	}
	return paths, nil
}
