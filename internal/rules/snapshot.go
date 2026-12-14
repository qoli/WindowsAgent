package rules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	files                  []snapshotFile
	packages               map[string]string
}

type snapshotFile struct {
	name      string
	data      []byte
	digest    string
	directory bool
}

const (
	maxSnapshotBytes   = 256 << 20
	maxSnapshotEntries = 16384
)

func (s *Store) Pin(ctx context.Context, id string) (*Snapshot, error) {
	if ctx == nil {
		return nil, errors.New("Rule snapshot context is required")
	}
	canonical, found, err := s.findRule(id, false)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fs.ErrNotExist
	}
	dir := filepath.Join(s.root, canonical)
	// A deployment swaps the Rules directory. Refuse an unstable selection,
	// including an in-place package edit with no manifest version change.
	files, hash, err := captureTree(ctx, dir, true)
	if err != nil {
		return nil, fmt.Errorf("snapshot Rule %s: %w", canonical, err)
	}
	_, check, err := captureTree(ctx, dir, false)
	if err != nil {
		return nil, fmt.Errorf("verify Rule %s: %w", canonical, err)
	}
	if check != hash {
		return nil, fmt.Errorf("Rule %s changed during snapshot", canonical)
	}
	var data []byte
	for _, file := range files {
		if file.name == RuleFilename {
			data = file.data
			break
		}
	}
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
	return &Snapshot{refs: 1, root: root, rule: canonical, generation: hash, descriptor: desc, files: files, packages: map[string]string{}}, nil
}

func captureTree(ctx context.Context, dir string, keep bool) ([]snapshotFile, string, error) {
	var files []snapshotFile
	remaining := int64(maxSnapshotBytes)
	entries := 0
	hash := sha256.New()
	err := filepath.WalkDir(dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		entries++
		if entries > maxSnapshotEntries {
			return errors.New("too many Rule snapshot entries")
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink in Rule snapshot: %s", rel)
		}
		// Skill files belong to the Harness. They never enter an Action snapshot.
		if rel == AgentsFilename {
			return nil
		}
		if (rel == "Skills" || rel == "Tools" || rel == "Tests" || rel == "Docs") && entry.IsDir() {
			return filepath.SkipDir
		}
		if entry.IsDir() {
			fmt.Fprintf(hash, "dir\x00%d\x00%s\n", len(rel), rel)
			if keep {
				files = append(files, snapshotFile{name: rel, directory: true})
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("non-regular Rule file: %s", rel)
		}
		f, err := os.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		expected, err := entry.Info()
		if err != nil {
			return err
		}
		if !os.SameFile(expected, info) || !info.Mode().IsRegular() || info.Size() > remaining {
			return errors.New("invalid or oversized Rule snapshot")
		}
		data, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
		if err != nil {
			return err
		}
		if int64(len(data)) != info.Size() {
			return fmt.Errorf("file changed during snapshot: %s", rel)
		}
		remaining -= int64(len(data))
		digest := fmt.Sprintf("%x", sha256.Sum256(data))
		fmt.Fprintf(hash, "file\x00%d\x00%s\x00%d\x00%s\n", len(rel), rel, len(data), digest)
		if keep {
			files = append(files, snapshotFile{name: rel, data: data, digest: digest})
		}
		return nil
	})
	return files, hex.EncodeToString(hash.Sum(nil)), err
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
	s.files = nil
	return os.RemoveAll(s.root)
}

func (s *Snapshot) Profile(id string) (RuntimeProfile, error) {
	p, ok := s.descriptor.RuntimeProfiles[id]
	if !ok {
		return RuntimeProfile{}, fmt.Errorf("runtime profile %s absent from Rule snapshot", id)
	}
	return RuntimeProfile{ID: id, RuleID: s.rule, Runtime: p.Runtime, Residency: p.Residency, ArtifactID: p.ArtifactID}, nil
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
		RegistrableAs:    append([]string(nil), d.RegistrableAs...), Root: root, Version: version}
	bound, err := CheckBinding(live, pinned)
	if err != nil {
		return Action{}, err
	}
	version.PackageSHA256, err = s.materialize(d.Path, root)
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

func (s *Snapshot) materialize(path, root string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refs == 0 {
		return "", errors.New("Rule snapshot is closed")
	}
	if hash, ok := s.packages[path]; ok {
		return hash, nil
	}
	found := false
	for _, file := range s.files {
		if file.directory && file.name == path {
			found = true
			break
		}
	}
	if !found {
		return "", fmt.Errorf("package %q missing at Rule admission: %w", path, fs.ErrNotExist)
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	hash := sha256.New()
	prefix := path + "/"
	for _, file := range s.files {
		name, ok := strings.CutPrefix(file.name, prefix)
		if !ok {
			continue
		}
		dst := filepath.Join(root, filepath.FromSlash(name))
		if file.directory {
			if err := os.MkdirAll(dst, 0700); err != nil {
				return "", err
			}
			fmt.Fprintf(hash, "dir\x00%d\x00%s\n", len(name), name)
			continue
		}
		// Overlapping package paths can share a staged file. Never truncate
		// a file that another loader may already have open.
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if errors.Is(err, fs.ErrExist) {
			staged, e := os.ReadFile(dst)
			if e != nil {
				return "", e
			}
			if fmt.Sprintf("%x", sha256.Sum256(staged)) != file.digest {
				return "", fmt.Errorf("snapshot file changed: %s", name)
			}
		} else if err != nil {
			return "", err
		} else {
			_, err = f.Write(file.data)
			if e := errors.Join(err, f.Close()); e != nil {
				return "", e
			}
		}
		fmt.Fprintf(hash, "file\x00%d\x00%s\x00%d\x00%s\n", len(name), name, len(file.data), file.digest)
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	s.packages[path] = digest
	return digest, nil
}
