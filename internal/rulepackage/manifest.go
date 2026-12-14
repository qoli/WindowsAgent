// Package rulepackage projects an executable workspace onto its runtime
// dependencies and verifies the same projection on both platforms.
package rulepackage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

type Source struct {
	GitRevision string `json:"gitRevision"`
	Dirty       bool   `json:"dirty"`
}

type Manifest struct {
	Version       int                   `json:"inventoryVersion"`
	RuleID        string                `json:"ruleId"`
	SchemaVersion int                   `json:"schemaVersion"`
	Generation    string                `json:"generation"`
	Source        Source                `json:"source"`
	Files         []ruleinventory.Entry `json:"files"`
}

var revision = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

func (m Manifest) Validate() error {
	if m.Version != ruleinventory.Version || m.SchemaVersion != rules.SchemaVersion || len(m.Files) == 0 {
		return errors.New("unsupported or empty Rule manifest")
	}
	if !ValidID(m.RuleID) || !revision.MatchString(m.Source.GitRevision) {
		return errors.New("invalid Rule ID or source revision")
	}
	if err := ruleinventory.Validate(m.Files); err != nil {
		return err
	}
	if ruleinventory.Digest(m.Files) != m.Generation {
		return errors.New("Rule generation differs from inventory")
	}
	if !slices.ContainsFunc(m.Files, func(e ruleinventory.Entry) bool { return e.Path == rules.RuleFilename }) {
		return errors.New("missing Rule descriptor")
	}
	return nil
}

func ValidID(id string) bool {
	return len(id) > 4 && strings.HasSuffix(strings.ToLower(id), ".exe") && !strings.Contains(id, "/") && ruleinventory.ValidatePath(id) == nil
}

func ReadManifest(dir string) (Manifest, error) {
	data, err := ruleinventory.Read(dir, "manifest.json", 8<<20)
	if err != nil {
		return Manifest{}, err
	}
	return ParseManifest(data)
}

func ParseManifest(data []byte) (Manifest, error) {
	var m Manifest
	if err := strictjson.Validate(data); err != nil {
		return m, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&m); err != nil {
		return m, err
	}
	return m, m.Validate()
}

type Diff struct {
	RuleID        string   `json:"ruleId"`
	Base          string   `json:"baseGeneration,omitempty"`
	Generation    string   `json:"generation"`
	Added         []string `json:"added"`
	Changed       []string `json:"changed"`
	Removed       []string `json:"removed"`
	TransferBytes int64    `json:"transferBytes"`
	NoOp          bool     `json:"noOp"`
}

func Compare(base *Manifest, next Manifest) (Diff, error) {
	d := Diff{RuleID: next.RuleID, Generation: next.Generation, Added: []string{}, Changed: []string{}, Removed: []string{}}
	if err := next.Validate(); err != nil {
		return d, err
	}
	old := map[string]ruleinventory.Entry{}
	if base != nil {
		if err := base.Validate(); err != nil {
			return d, err
		}
		if base.RuleID != next.RuleID {
			return d, errors.New("cannot compare different Rules")
		}
		d.Base = base.Generation
		for _, f := range base.Files {
			old[f.Path] = f
		}
	}
	d.NoOp = d.Base == next.Generation
	for _, f := range next.Files {
		previous, ok := old[f.Path]
		delete(old, f.Path)
		if !ok {
			d.Added = append(d.Added, f.Path)
		} else if f != previous {
			d.Changed = append(d.Changed, f.Path)
		} else {
			continue
		}
		d.TransferBytes += f.Size
	}
	for p := range old {
		d.Removed = append(d.Removed, p)
	}
	slices.Sort(d.Removed)
	return d, nil
}

type Candidate struct {
	Manifest Manifest
	Files    map[string][]byte
}

// Write creates a new, frozen build. Never merge into a previous build or
// silently pick up edits made between planning and publication.
func (c Candidate) Write(dest string) (err error) {
	if err = c.Manifest.Validate(); err != nil {
		return err
	}
	if err = os.Mkdir(dest, 0700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(dest))
		}
	}()
	payload := filepath.Join(dest, "payload")
	if err = WritePayload(payload, c.Manifest, c.Files); err != nil {
		return err
	}
	if _, err = Verify(payload, c.Manifest); err != nil {
		return err
	}
	data, err := json.Marshal(c.Manifest)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dest, "manifest.json"), data, 0600)
}

func WritePayload(dir string, m Manifest, files map[string][]byte) error {
	if err := m.Validate(); err != nil {
		return err
	}
	if len(files) != len(m.Files) {
		return errors.New("unexpected payload member count")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	for _, f := range m.Files {
		data, ok := files[f.Path]
		if !ok || int64(len(data)) != f.Size || ruleinventory.Hash(data) != f.SHA256 {
			return fmt.Errorf("changed member %s", f.Path)
		}
		p := filepath.Join(dir, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(p, data, 0600); err != nil {
			return err
		}
	}
	return nil
}
