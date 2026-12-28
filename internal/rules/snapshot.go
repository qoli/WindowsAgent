package rules

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/qoli/WindowsAgent/internal/imagefx"
	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
)

// Version identifies the bytes selected at admission. Generation covers the
// descriptor and all packages, including children chosen later by Starlark.
type Version struct {
	Generation    string `json:"generation"`
	PackageSHA256 string `json:"packageSha256,omitempty"`
	ProfileSHA256 string `json:"profileSha256,omitempty"`
}

// Snapshot is a private, ref-counted view of one Rule. Only selected packages
// are materialized for path-based loaders and child Windows processes.
type Snapshot struct {
	mu                     sync.Mutex
	refs                   int
	root, rule, generation string
	descriptor             Descriptor
	files                  ruleinventory.Tree
	lease                  *os.File
	packages               map[string]string
}

func (s *Store) Pin(ctx context.Context, id string) (*Snapshot, error) {
	if ctx == nil {
		return nil, errors.New("Rule snapshot context is required")
	}
	s, err := s.View()
	if err != nil {
		return nil, err
	}
	canonical, found, err := s.findRule(id, false)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fs.ErrNotExist
	}
	dir := s.directory(canonical)
	var lease *os.File
	exclude := workspaceOnly
	if s.installed {
		exclude = nil
		lockDir, err := rulefs.EnsureDir(filepath.Dir(s.root), "RuleDeployments", "leases")
		if err != nil {
			return nil, err
		}
		lease, err = rulefs.Lock(lockDir, s.active[canonical].Generation, false, true)
		if err != nil {
			return nil, err
		}
		defer func() {
			if lease != nil {
				lease.Close()
			}
		}()
	}
	first, err := ruleinventory.Scan(ctx, dir, true, exclude)
	if err != nil {
		return nil, fmt.Errorf("snapshot Rule %s: %w", canonical, err)
	}
	hash := ruleinventory.Digest(first.Entries)
	if s.installed && hash != s.active[canonical].Generation {
		return nil, errors.New("pinned bytes differ from selected generation")
	}
	second, err := ruleinventory.Scan(ctx, dir, false, exclude)
	if err != nil {
		return nil, fmt.Errorf("verify Rule %s: %w", canonical, err)
	}
	if ruleinventory.Digest(second.Entries) != hash {
		return nil, fmt.Errorf("Rule %s changed during snapshot", canonical)
	}
	data := first.Data[RuleFilename]
	if len(data) == 0 || len(data) > maxRuleJSONBytes {
		return nil, errors.New("missing or oversized Rule descriptor")
	}
	var desc Descriptor
	if err := decodeStrictJSON(data, &desc); err != nil {
		return nil, err
	}
	if err := validateDescriptor(desc); err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp("", "windowsagent-snapshot-")
	if err != nil {
		return nil, err
	}
	rule := filepath.Join(root, canonical)
	if err = os.Mkdir(rule, 0700); err == nil {
		err = os.WriteFile(filepath.Join(rule, RuleFilename), data, 0600)
	}
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(root))
	}
	snap := &Snapshot{refs: 1, root: root, rule: canonical, generation: hash, descriptor: desc, files: first, packages: map[string]string{}, lease: lease}
	lease = nil
	return snap, nil
}

func workspaceOnly(name string) bool {
	switch name {
	case AgentsFilename, "Skills", "Tools", "Tests", "Docs", ".DS_Store":
		return true
	}
	return false
}

func (s *Snapshot) Root() string      { return s.root }
func (s *Snapshot) Version() *Version { return &Version{Generation: s.generation} }

func (s *Snapshot) Retain() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refs == 0 {
		return errors.New("Rule snapshot is closed")
	}
	s.refs++
	return nil
}

func (s *Snapshot) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refs == 0 {
		return errors.New("Rule snapshot already closed")
	}
	s.refs--
	if s.refs > 0 {
		return nil
	}
	s.files = ruleinventory.Tree{}
	var release error
	if s.lease != nil {
		release = s.lease.Close()
	}
	return errors.Join(release, os.RemoveAll(s.root))
}

func (s *Snapshot) Profile(id string) (RuntimeProfile, error) {
	p, ok := s.descriptor.RuntimeProfiles[id]
	if !ok {
		return RuntimeProfile{}, fmt.Errorf("runtime profile %s absent from Rule snapshot", id)
	}
	return RuntimeProfile{ID: id, RuleID: s.rule, Runtime: p.Runtime, Residency: p.Residency, ArtifactID: p.ArtifactID}, nil
}

// CaptureFX resolves a named preset without binding or running any Action.
func (s *Snapshot) CaptureFX(profileID, name string) (*imagefx.Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refs == 0 {
		return nil, errors.New("Rule snapshot is closed")
	}
	cfg, err := s.descriptor.RuntimeProfiles[profileID].CaptureFX(name)
	if err != nil {
		return nil, err
	}
	return cfg.Compile(s.files.Data)
}

// Bind keeps the admitted package but never grants eligibility missing from
// either version. A changed execution contract invalidates the dispatch.
func (s *Snapshot) Bind(live Action) (Action, error) {
	if s == nil {
		return live, nil
	}
	d, ok := s.descriptor.Actions[live.ID]
	if !ok || s.rule != live.RuleID {
		return Action{}, fmt.Errorf("Action %q is not in the admitted Rule %s", live.ID, s.rule)
	}
	root := filepath.Join(s.root, s.rule, filepath.FromSlash(d.Path))
	version := s.Version()
	if d.RuntimeProfile != "" {
		p, err := s.Profile(d.RuntimeProfile)
		if err != nil {
			return Action{}, err
		}
		b, err := json.Marshal(p)
		if err != nil {
			return Action{}, err
		}
		version.ProfileSHA256 = fmt.Sprintf("%x", sha256.Sum256(b))
	}
	pinned := Action{ID: live.ID, RuleID: s.rule, Runtime: d.Runtime, RuntimeProfile: d.RuntimeProfile,
		Execution: resolvedActionExecution(d.Execution), Exposure: resolvedActionExposure(d.Exposure),
		SequenceEligible: slicesContains(s.descriptor.EphemeralActionSequence.AllowedActions, live.ID),
		RegistrableAs:    append([]string(nil), d.RegistrableAs...), Root: root, RuleRoot: filepath.Join(s.root, s.rule), Version: version}
	bound, err := CheckBinding(live, pinned)
	if err != nil {
		return Action{}, err
	}
	version.PackageSHA256, err = s.materialize(d, root)
	return bound, err
}

// CheckBinding is also used by the separate Observation Job immediately
// before it opens a staged package.
func CheckBinding(live, pinned Action) (Action, error) {
	if live.ID != pinned.ID || live.RuleID != pinned.RuleID || live.Execution != pinned.Execution || live.Runtime != pinned.Runtime || live.RuntimeProfile != pinned.RuntimeProfile || live.Exposure != pinned.Exposure {
		return Action{}, fmt.Errorf("Action %q execution contract changed after admission", live.ID)
	}
	pinned.Invocation = pinned.support()
	pinned.SequenceEligible = pinned.SequenceEligible && live.SequenceEligible
	return pinned, nil
}

func (s *Snapshot) materialize(d ActionDeclaration, root string) (string, error) {
	path := d.Path
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refs == 0 {
		return "", errors.New("Rule snapshot is closed")
	}
	if hash, ok := s.packages[path]; ok {
		return hash, nil
	}
	if !s.files.Dirs[path] {
		return "", fmt.Errorf("package %q missing at Rule admission: %w", path, fs.ErrNotExist)
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	shared, err := d.SharedFiles(s.files.Data[path+"/manifest.json"])
	if err != nil {
		return "", err
	}
	for _, name := range shared {
		data, ok := s.files.Data[name]
		if !ok {
			return "", fmt.Errorf("missing pinned dependency %q", name)
		}
		if err := stageFile(filepath.Join(s.root, s.rule, filepath.FromSlash(name)), data, ruleinventory.Hash(data)); err != nil {
			return "", err
		}
	}
	var members []ruleinventory.Entry
	prefix := path + "/"
	for _, file := range s.files.Entries {
		name, ok := strings.CutPrefix(file.Path, prefix)
		if !ok {
			continue
		}
		data := s.files.Data[file.Path]
		file.Path = name
		members = append(members, file)
		dst := filepath.Join(root, filepath.FromSlash(name))
		if err := stageFile(dst, data, file.SHA256); err != nil {
			return "", err
		}
	}
	digest := ruleinventory.Digest(members)
	s.packages[path] = digest
	return digest, nil
}

func stageFile(dst string, data []byte, hash string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	// Overlapping package paths can share a staged file. Never truncate
	// a file that another loader may already have open.
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, fs.ErrExist) {
		staged, e := os.ReadFile(dst)
		if e != nil {
			return e
		}
		if fmt.Sprintf("%x", sha256.Sum256(staged)) != hash {
			return fmt.Errorf("snapshot file changed: %s", filepath.Base(dst))
		}
	} else if err != nil {
		return err
	} else {
		_, err = f.Write(data)
		if e := errors.Join(err, f.Close()); e != nil {
			return e
		}
	}
	return nil
}
