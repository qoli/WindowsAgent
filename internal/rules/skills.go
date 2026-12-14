package rules

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/qoli/WindowsAgent/internal/skillpackage"
)

var ErrSkillPublication = errors.New("invalid Skill publication")

// SkillPaths is an optional v6 declaration. Absence publishes nothing.
type SkillPaths []string

func (paths *SkillPaths) UnmarshalJSON(data []byte) error {
	var list []string
	if err := json.Unmarshal(data, &list); err != nil || list == nil || len(list) > skillpackage.MaxSkills {
		return fmt.Errorf("%w: skills must be a bounded array of unique Skills/<name> paths", ErrSkillPublication)
	}
	seen := map[string]bool{}
	for _, p := range list {
		name, ok := strings.CutPrefix(p, "Skills/")
		if !ok || !skillpackage.ValidName(name) || seen[name] {
			return fmt.Errorf("%w: invalid or duplicate Skill path %q", ErrSkillPublication, p)
		}
		seen[name] = true
	}
	*paths = list
	return nil
}

// ReadSkills and ReadSkill require the canonical executable name. A path
// component from a client is never used to open an unregistered file.
func (s *Store) ReadSkills(id string) ([]skillpackage.Entry, error) {
	entries, _, err := s.loadSkills(id, "")
	return entries, err
}

func (s *Store) ReadSkill(id, name string) (skillpackage.Entry, []byte, error) {
	if !skillpackage.ValidName(name) {
		return skillpackage.Entry{}, nil, fs.ErrNotExist
	}
	entries, data, err := s.loadSkills(id, name)
	if err != nil {
		return skillpackage.Entry{}, nil, err
	}
	return entries[0], data, nil
}

func (s *Store) loadSkills(id, selected string) ([]skillpackage.Entry, []byte, error) {
	_, found, err := s.findRule(id, true)
	if err != nil {
		return nil, nil, err
	}
	if !found {
		return nil, nil, fs.ErrNotExist
	}
	p, err := s.readPublication(id, selected)
	return p.entries, p.archive, err
}

type publication struct {
	description string
	entries     []skillpackage.Entry
	archive     []byte
}

// Both Capture and Companion read one canonical Rule. Stat the open directory
// to obtain its identity before reading the descriptor. On Windows, Lstat
// alone can defer the identity lookup until after a deployment swaps Rules.
func (s *Store) readPublication(id, selected string) (publication, error) {
	dir := filepath.Join(s.root, id)
	f, err := os.Open(dir)
	if err != nil {
		return publication{}, fmt.Errorf("%w: open Rule directory: %v", ErrSkillPublication, err)
	}
	before, err := f.Stat()
	f.Close()
	if err != nil {
		return publication{}, fmt.Errorf("%w: stat Rule directory: %v", ErrSkillPublication, err)
	}
	desc, err := s.readDescriptor(id)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return publication{}, fmt.Errorf("%w: missing Rule descriptor", ErrSkillPublication)
		}
		return publication{}, err
	}
	entries, data, err := readSkillFolders(dir, desc.Skills, selected)
	if err != nil {
		return publication{}, err
	}
	if after, err := os.Lstat(dir); err != nil || !os.SameFile(before, after) {
		return publication{}, fmt.Errorf("%w: Rule changed during discovery", ErrSkillPublication)
	}
	return publication{description: desc.Description, entries: entries, archive: data}, nil
}

func readSkillFolders(dir string, paths SkillPaths, selected string) ([]skillpackage.Entry, []byte, error) {
	entries := make([]skillpackage.Entry, 0, len(paths))
	for _, p := range paths {
		name := strings.TrimPrefix(p, "Skills/")
		if selected != "" && name != selected {
			continue
		}
		entry, data, err := skillpackage.Load(dir, name, selected != "")
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %q: %v", ErrSkillPublication, name, err)
		}
		entries = append(entries, entry)
		if selected != "" {
			return entries, data, nil
		}
	}
	if selected != "" {
		return nil, nil, fs.ErrNotExist
	}
	return entries, nil, nil
}
