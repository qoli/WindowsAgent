package rules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

const ActiveFile = "active.json"

type Source struct {
	GitRevision string `json:"gitRevision"`
	Dirty       bool   `json:"dirty"`
}

type Activation struct {
	Generation   string    `json:"generation"`
	DeploymentID string    `json:"deploymentId"`
	InstalledAt  time.Time `json:"installedAt"`
	Source       Source    `json:"source"`
}

type Index struct {
	SchemaVersion int                   `json:"schemaVersion"`
	Rules         map[string]Activation `json:"rules"`
}

var deploymentID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var revision = regexp.MustCompile(`^([a-f0-9]{40}|[a-f0-9]{64})$`)

func ValidDeploymentID(s string) bool { return deploymentID.MatchString(s) }
func (s Source) Valid() bool          { return revision.MatchString(s.GitRevision) }
func ValidID(id string) bool          { return validateRuleID(id) == nil }

func EmptyIndex() Index { return Index{SchemaVersion: 1, Rules: map[string]Activation{}} }

func (idx Index) Validate() error {
	if idx.SchemaVersion != 1 || idx.Rules == nil || len(idx.Rules) > 1024 {
		return errors.New("invalid active Rule index")
	}
	seen := map[string]bool{}
	transactions := map[string]bool{}
	for id, entry := range idx.Rules {
		key := normalizeExecutable(id)
		if !ValidID(id) || seen[key] || !ruleinventory.ValidHash(entry.Generation) || !ValidDeploymentID(entry.DeploymentID) || transactions[entry.DeploymentID] || entry.InstalledAt.IsZero() || !entry.Source.Valid() {
			return fmt.Errorf("invalid or duplicate active Rule %q", id)
		}
		seen[key] = true
		transactions[entry.DeploymentID] = true
	}
	return nil
}

func ParseIndex(data []byte) (Index, error) {
	var idx Index
	if err := strictjson.Validate(data); err != nil {
		return idx, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&idx); err != nil {
		return idx, err
	}
	return idx, idx.Validate()
}

func ReadIndex(root string) (Index, error) {
	var idx Index
	if err := ruleinventory.Directory(root); err != nil {
		return idx, err
	}
	if err := rulefs.ReadJSON(filepath.Join(root, ActiveFile), 1<<20, &idx); err != nil {
		return idx, fmt.Errorf("read active Rule index: %w", err)
	}
	return idx, idx.Validate()
}

func VersionDir(root, id, generation string) (string, error) {
	if !ValidID(id) || !ruleinventory.ValidHash(generation) {
		return "", errors.New("invalid Rule version path")
	}
	for _, part := range []string{id, "versions", generation} {
		root = filepath.Join(root, part)
		if err := ruleinventory.Directory(root); err != nil {
			return "", fmt.Errorf("invalid active directory for %q: %w", id, err)
		}
	}
	return root, nil
}

// OpenInstalled is strict even if an index goes missing. Source checkout
// enumeration and private snapshots use New and never substitute for it.
func OpenInstalled(root string) (*Store, error) {
	store, err := New(root)
	if err != nil {
		return nil, err
	}
	if !store.installed {
		return nil, errors.New("missing active Rule index, migrate the installation before startup")
	}
	if _, err := store.View(); err != nil {
		return nil, err
	}
	return store, nil
}

// View reads one index per operation. Nested lookups on that view retain the
// same selection. Each new operation starts from the long-lived Store.
func (s *Store) View() (*Store, error) {
	if s == nil {
		return nil, errors.New("rule store is required")
	}
	if !s.installed || s.selected != nil {
		return s, nil
	}
	index, err := ReadIndex(s.root)
	if err != nil {
		return nil, err
	}
	dirs := map[string]string{}
	for id, entry := range index.Rules {
		dir, err := VersionDir(s.root, id, entry.Generation)
		if err != nil {
			return nil, err
		}
		dirs[id] = dir
	}
	return &Store{root: s.root, installed: true, selected: dirs, active: index.Rules}, nil
}

func (s *Store) Activation(id string) (Activation, error) {
	view, err := s.View()
	if err != nil {
		return Activation{}, err
	}
	a, ok := view.active[id]
	if !ok {
		return Activation{}, fs.ErrNotExist
	}
	return a, nil
}

func (s *Store) Directory(id string) (string, error) {
	view, err := s.View()
	if err != nil {
		return "", err
	}
	canonical, found, err := view.findRule(id, true)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fs.ErrNotExist
	}
	return view.directory(canonical), nil
}

// VerifySelection compares the byte inventory for a selected installed Rule.
// Workspace and private snapshot stores have no active deployment.
func (s *Store) VerifySelection(ctx context.Context, id string) error {
	view, err := s.View()
	if err != nil {
		return err
	}
	if !view.installed {
		return nil
	}
	active, ok := view.active[id]
	if !ok {
		return fs.ErrNotExist
	}
	tree, err := ruleinventory.Scan(ctx, view.directory(id), false, nil)
	if err != nil {
		return err
	}
	if ruleinventory.Digest(tree.Entries) != active.Generation {
		return fmt.Errorf("active Rule bytes differ from generation for %s", id)
	}
	return nil
}

// ResolveConfig selects the installed Rule once at process startup. Legacy
// task paths are selectors only, never standalone configuration files.
func ResolveConfig(name, id, kind string) (dir, owner string, err error) {
	_, dir, owner, err = OpenObservation(name, id, kind)
	return dir, owner, err
}

// OpenObservation returns the live installed index alongside a pinned
// observation configuration. Resolve foreground changes through the store
// without switching the recording configuration.
func OpenObservation(name, id, kind string) (store *Store, dir, owner string, err error) {
	if kind != "Evidence" && kind != "VisualLog" {
		return nil, "", "", errors.New("invalid observation configuration kind")
	}
	root := filepath.Dir(name)
	if id == "" {
		parent := root
		exe := filepath.Dir(parent)
		root = filepath.Dir(exe)
		if !strings.EqualFold(filepath.Base(root), "Rules") || filepath.Base(parent) != kind || filepath.Base(name) != "config.json" {
			return nil, "", "", errors.New("observation requires an installed Rule configuration")
		}
		id = filepath.Base(exe)
	} else if filepath.Base(name) != ActiveFile {
		return nil, "", "", errors.New("--rule-id requires the active index")
	}
	store, err = OpenInstalled(root)
	if err != nil {
		return nil, "", "", err
	}
	dir, owner, err = store.ObservationDirectory(id)
	if err != nil {
		return nil, "", "", err
	}
	return store, dir, owner, nil
}

// ObservationDirectory resolves an executable spelling to its canonical Rule.
func (s *Store) ObservationDirectory(id string) (dir, owner string, err error) {
	view, err := s.View()
	if err != nil {
		return "", "", err
	}
	owner, found, err := view.findRule(id, false)
	if err != nil {
		return "", "", err
	}
	if !found {
		return "", "", fs.ErrNotExist
	}
	return view.directory(owner), owner, nil
}
