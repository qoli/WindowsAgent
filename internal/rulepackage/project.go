package rulepackage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/qoli/WindowsAgent/internal/actioncheck"
	"github.com/qoli/WindowsAgent/internal/evidence"
	"github.com/qoli/WindowsAgent/internal/imagefx"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/strictjson"
	"github.com/qoli/WindowsAgent/internal/visuallog"
)

const (
	EvidenceConfig  = "Evidence/config.json"
	VisualLogConfig = "VisualLog/config.json"
	ScreenParser    = "screenparser-onnx-dml-v1"
)

// Build validates the selected source and the resulting runtime-only tree.
// Unrelated workspaces do not participate in this per-Rule operation.
func Build(dir, id string, source Source) (Candidate, actioncheck.Result, error) {
	var c Candidate
	var report actioncheck.Result
	files, err := project(dir, id, true)
	if err != nil {
		return c, report, err
	}
	if _, err = check(dir, id); err != nil {
		return c, report, fmt.Errorf("source: %w", err)
	}
	entries, err := ruleinventory.FromFiles(files)
	if err != nil {
		return c, report, err
	}
	m := Manifest{Version: ruleinventory.Version, SchemaVersion: rules.SchemaVersion, RuleID: id, Source: source, Files: entries, Generation: ruleinventory.Digest(entries)}
	tmp, err := os.MkdirTemp("", "windows-rule-build-")
	if err != nil {
		return c, report, err
	}
	defer os.RemoveAll(tmp)
	dest := filepath.Join(tmp, id)
	if err = WritePayload(dest, m, files); err != nil {
		return c, report, err
	}
	report, err = Verify(dest, m)
	if err != nil {
		return c, report, fmt.Errorf("runtime: %w", err)
	}
	return Candidate{m, files}, report, nil
}

// Verify recomputes bytes and reconstructs the dependency closure independently
// of the supplied inventory before allowing any package to be installed.
func Verify(dir string, m Manifest) (actioncheck.Result, error) {
	var result actioncheck.Result
	if err := m.Validate(); err != nil {
		return result, err
	}
	tree, err := ruleinventory.Scan(context.Background(), dir, false, nil)
	if err != nil {
		return result, err
	}
	if !slices.Equal(tree.Entries, m.Files) {
		return result, errors.New("installed inventory differs from manifest")
	}
	files, err := project(dir, m.RuleID, false)
	if err != nil {
		return result, err
	}
	entries, err := ruleinventory.FromFiles(files)
	if err != nil {
		return result, err
	}
	if !slices.Equal(entries, m.Files) {
		return result, errors.New("payload includes undeclared members")
	}
	dirs := map[string]bool{".": true}
	for _, e := range entries {
		for name := path.Dir(e.Path); name != "."; name = path.Dir(name) {
			dirs[name] = true
		}
	}
	for dir := range tree.Dirs {
		if !dirs[dir] {
			return result, fmt.Errorf("undeclared directory %q", dir)
		}
	}
	return check(dir, m.RuleID)
}

func check(dir, id string) (actioncheck.Result, error) {
	store, err := rules.Selected(filepath.Dir(dir), map[string]string{id: dir})
	if err != nil {
		return actioncheck.Result{}, err
	}
	r, err := actioncheck.CheckStore(store)
	if err == nil && !r.Valid {
		err = fmt.Errorf("validation failed for %s: %v", id, r.Issues)
	}
	return r, err
}

func project(dir, id string, source bool) (map[string][]byte, error) {
	if !ValidID(id) || !filepath.IsAbs(dir) {
		return nil, errors.New("invalid Rule root or executable")
	}
	b, err := ruleinventory.Read(dir, rules.RuleFilename, 64<<10)
	if err != nil {
		return nil, err
	}
	return projectDescriptor(dir, id, source, b)
}

func projectDescriptor(dir, id string, source bool, b []byte) (map[string][]byte, error) {
	d, err := rules.ParseDescriptor(b)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{rules.RuleFilename: b}
	remaining := int64(ruleinventory.MaxBytes - len(b))
	addShared := func(shared []string) error {
		for _, name := range shared {
			if _, ok := files[name]; ok {
				continue
			}
			data, err := ruleinventory.Read(dir, name, imagefx.MaxSourceBytes)
			if err != nil {
				return fmt.Errorf("dependency %s: %w", name, err)
			}
			remaining -= int64(len(data))
			if remaining < 0 || len(files) >= ruleinventory.MaxEntries {
				return errors.New("payload exceeds Rule budget")
			}
			files[name] = data
		}
		return nil
	}
	for id, profile := range d.RuntimeProfiles {
		for name := range profile.CapturePresets {
			cfg, err := profile.CaptureFX(name)
			if err != nil {
				return nil, err
			}
			if err = addShared(cfg.Files()); err != nil {
				return nil, fmt.Errorf("capture preset %s/%s: %w", id, name, err)
			}
			if _, err = cfg.Compile(files); err != nil {
				return nil, fmt.Errorf("capture preset %s/%s: %w", id, name, err)
			}
		}
	}
	ids := make([]string, 0, len(d.Actions))
	for key := range d.Actions {
		ids = append(ids, key)
	}
	sort.Strings(ids)
	seen := map[string]string{}
	for _, key := range ids {
		a := d.Actions[key]
		if err = ruleinventory.ValidatePath(a.Path); err != nil {
			return nil, err
		}
		if prev, ok := seen[a.Path]; ok {
			if prev != a.Runtime {
				return nil, fmt.Errorf("package %q used with incompatible loaders", a.Path)
			}
			continue
		}
		seen[a.Path] = a.Runtime
		pkg, err := members(dir, a, source)
		if err != nil {
			return nil, fmt.Errorf("Action %s: %w", key, err)
		}
		shared, err := a.SharedFiles(pkg["manifest.json"])
		if err != nil {
			return nil, fmt.Errorf("Action %s dependencies: %w", key, err)
		}
		if err := addShared(shared); err != nil {
			return nil, fmt.Errorf("Action %s: %w", key, err)
		}
		for name, data := range pkg {
			remaining -= int64(len(data))
			if remaining < 0 || len(files) >= ruleinventory.MaxEntries {
				return nil, errors.New("payload exceeds Rule budget")
			}
			dst := a.Path + "/" + name
			if _, ok := files[dst]; ok {
				return nil, fmt.Errorf("overlapping package path %s", dst)
			}
			files[dst] = data
		}
	}
	if err = addConfig(dir, id, files); err != nil {
		return nil, err
	}
	return files, nil
}

func addConfig(dir, id string, files map[string][]byte) error {
	var tap string
	for _, name := range []string{EvidenceConfig, VisualLogConfig} {
		configDir := filepath.Join(dir, path.Dir(name))
		if err := ruleinventory.Directory(configDir); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		b, err := ruleinventory.Read(dir, name, 64<<10)
		if errors.Is(err, os.ErrNotExist) {
			// Removing config.json can leave an empty workspace directory.
			// A nonempty directory with a misspelled config must still fail.
			entries, readErr := os.ReadDir(configDir)
			if readErr != nil {
				return readErr
			}
			if len(entries) == 0 {
				continue
			}
		}
		if err != nil {
			return err
		}
		switch name {
		case EvidenceConfig:
			cfg, err := evidence.ParseConfig(b)
			if err != nil {
				return err
			}
			if strings.ToLower(cfg.TargetExecutable) != strings.ToLower(id) {
				return errors.New("Evidence executable mismatch")
			}
			tap = cfg.FrameTap.Name
		case VisualLogConfig:
			cfg, err := visuallog.ParseConfig(b)
			if err != nil {
				return err
			}
			if strings.ToLower(cfg.TargetExecutable) != strings.ToLower(id) || cfg.Evidence.FrameTapName != tap {
				return errors.New("Visual Log executable or Evidence frame tap mismatch")
			}
		}
		files[name] = b
	}
	return nil
}

type memberSet struct {
	Version uint32   `json:"runtimePackageVersion"`
	Task    string   `json:"taskDocument"`
	Files   []string `json:"files"`
	Input   string   `json:"inputSchema"`
	Output  string   `json:"outputSchema"`
}

// The runtime registry owns semantic validation. This switch specifies which
// files each registered loader opens, including formats without a files list.
func members(dir string, a rules.ActionDeclaration, source bool) (map[string][]byte, error) {
	data, err := ruleinventory.Read(dir, a.Path+"/manifest.json", 1<<20)
	if err != nil {
		return nil, err
	}
	if err = strictjson.Validate(data); err != nil {
		return nil, err
	}
	var info memberSet
	if err = json.Unmarshal(data, &info); err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	var required []string
	var versioned bool
	switch a.Runtime {
	case rules.ObservationRuntimeV1, rules.PureDecisionRuntimeV1, rules.CompositeActionRuntimeV1, rules.StreamingActionRuntimeV1, rules.WindowsKeyActionRuntimeV1:
		if len(info.Files) == 0 {
			return nil, errors.New("missing loader member list")
		}
		required = info.Files
		versioned = true
	case rules.WindowsPointerActionRuntimeV1:
		versioned = true
		required = []string{info.Input, info.Output}
	case rules.PpOcrActionRuntimeV1, rules.PpOcrTextRegionsActionRuntimeV1:
		required = []string{info.Input, info.Output}
	case ScreenParser:
		// External models and workers are provisioned separately.
	default:
		return nil, fmt.Errorf("unsupported package runtime %q", a.Runtime)
	}
	if versioned {
		if source {
			if info.Task != "TASK.md" || fields["taskDocument"] == nil || fields["runtimePackageVersion"] != nil {
				return nil, errors.New("expected a source manifest with TASK.md")
			}
			delete(fields, "taskDocument")
			fields["runtimePackageVersion"] = json.RawMessage("1")
			if info.Files != nil {
				if !slices.Contains(required, "TASK.md") {
					return nil, errors.New("TASK.md missing from files")
				}
				required = slices.DeleteFunc(slices.Clone(required), func(s string) bool { return s == "TASK.md" })
				fields["files"], err = json.Marshal(required)
				if err != nil {
					return nil, err
				}
			}
			data, err = json.Marshal(fields)
			if err != nil {
				return nil, err
			}
		} else if info.Version != 1 || fields["taskDocument"] != nil {
			return nil, errors.New("expected runtime manifest version 1 without taskDocument")
		}
	} else if fields["runtimePackageVersion"] != nil || fields["taskDocument"] != nil || fields["files"] != nil {
		return nil, errors.New("unexpected fields for fixed-layout package")
	}

	if source && a.Runtime != ScreenParser {
		task, err := ruleinventory.Read(dir, a.Path+"/TASK.md", 4<<20)
		if err != nil {
			return nil, err
		}
		if len(bytes.TrimSpace(task)) == 0 {
			return nil, errors.New("empty source TASK.md")
		}
	}
	files := map[string][]byte{"manifest.json": data}
	limit := int64(ruleinventory.MaxBytes)
	for _, name := range required {
		if err := ruleinventory.ValidatePath(name); err != nil {
			return nil, err
		}
		if _, dup := files[name]; dup || strings.EqualFold(path.Base(name), "TASK.md") || strings.EqualFold(path.Base(name), "AGENTS.md") {
			return nil, fmt.Errorf("invalid runtime member %q", name)
		}
		b, err := ruleinventory.Read(dir, a.Path+"/"+name, limit)
		if err != nil {
			return nil, err
		}
		limit -= int64(len(b))
		files[name] = b
	}
	return files, nil
}
