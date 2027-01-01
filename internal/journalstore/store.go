// Package journalstore owns persistent Harness evidence independently of
// caller workspaces, runner presence and the Inspector process.
package journalstore

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/qoli/WindowsAgent/internal/episodelive"
)

const Protocol = "windowsagent-realtime-journal-v1"

type Metadata struct {
	Task
	Protocol string     `json:"protocol"`
	ID       string     `json:"journalId"`
	Created  time.Time  `json:"created"`
	Closed   *time.Time `json:"closed,omitempty"`
	Name     string     `json:"name"`
	Producer string     `json:"producer"`
}

var idPattern = regexp.MustCompile(`^jr_[0-9]{8}_[0-9a-f]{32}$`)

func (m Metadata) Valid(dir string) bool {
	return m.Protocol == Protocol && idPattern.MatchString(m.ID) && m.ID == filepath.Base(dir) && !m.Created.IsZero()
}

// A retained workspace copy must not shadow the authoritative journal.
func (m Metadata) Canonical(root string) string {
	day := m.Created.UTC()
	return filepath.Join(root, "Core", "data", "realtime-journals", day.Format("2006"), day.Format("01"), day.Format("02"), m.ID)
}

// Allocate creates an exclusive directory. The requested --out path is
// published separately, after the journal is ready.
func Allocate(alias string, options Options) (string, Metadata, error) {
	var m Metadata
	root, err := episodelive.StateRoot()
	if err != nil {
		return "", m, err
	}
	now := time.Now().UTC()
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return "", m, err
	}
	name, task, err := options.Resolve()
	if err != nil {
		return "", m, err
	}
	if name == "" {
		name = filepath.Base(alias)
		if name == "go" || name == "episode" {
			name = filepath.Base(filepath.Dir(alias))
		}
	}
	m = Metadata{Task: task, Protocol: Protocol, ID: fmt.Sprintf("jr_%s_%x", now.Format("20060102"), nonce), Created: now, Name: name, Producer: filepath.Base(os.Args[0])}
	if m.TaskID == "" {
		m.TaskID = m.ID
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return "", m, err
	}
	dir := root
	for _, part := range []string{"Core", "data", "realtime-journals", now.Format("2006"), now.Format("01"), now.Format("02")} {
		dir = filepath.Join(dir, part)
		if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return "", m, err
		}
		st, err := os.Lstat(dir)
		if err != nil {
			return "", m, err
		}
		if !st.IsDir() {
			return "", m, os.ErrPermission
		}
		if _, err = os.Lstat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
			return "", m, os.ErrPermission
		}
	}
	dir = filepath.Join(dir, m.ID)
	if err = os.Mkdir(dir, 0700); err != nil {
		return "", m, err
	}
	return dir, m, nil
}
