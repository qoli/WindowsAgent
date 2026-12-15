package ruledeploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rulepackage"
	"github.com/qoli/WindowsAgent/internal/rules"
)

var ErrPrerequisite = errors.New("separate runtime maintenance required")

// CheckGlobal rechecks the latest complete descriptor set under the commit
// lock. Package validation is done before taking that lock.
func CheckGlobal(root string, index rules.Index) error {
	if err := index.Validate(); err != nil {
		return err
	}
	owners := map[string]string{}
	for id, entry := range index.Rules {
		dir, err := rules.VersionDir(root, id, entry.Generation)
		if err != nil {
			return err
		}
		b, err := ruleinventory.Read(dir, rules.RuleFilename, 64<<10)
		if err != nil {
			return err
		}
		desc, err := rules.ParseDescriptor(b)
		if err != nil {
			return err
		}
		for action := range desc.Actions {
			if other := owners[action]; other != "" {
				return fmt.Errorf("duplicate Action %q across %q and %q", action, other, id)
			}
			owners[action] = id
		}
	}
	return nil
}

func (e *Engine) base(p Plan) (string, *rulepackage.Manifest, error) {
	idx, err := rules.ReadIndex(e.root)
	if err != nil {
		return "", nil, err
	}
	a := idx.Rules[p.RuleID]
	if p.Base != Identity(a) {
		return "", nil, ErrConflict
	}
	for id := range idx.Rules {
		if id != p.RuleID && strings.EqualFold(id, p.RuleID) {
			return "", nil, errors.New("noncanonical Rule ID")
		}
	}
	if a.Generation == "" {
		return "", nil, nil
	}
	previous, err := e.Receipt(a.DeploymentID)
	if err != nil {
		return "", nil, err
	}
	if previous.State != Verified {
		return "", nil, errors.New("reconcile pending deployment before updating this Rule")
	}
	dir, m, err := e.installed(p.RuleID, a)
	return dir, &m, err
}

func requireCompatible(base *rulepackage.Manifest, m rulepackage.Manifest) error {
	if base == nil {
		return nil
	}
	for _, name := range []string{rulepackage.EvidenceConfig, rulepackage.VisualLogConfig} {
		lookup := func(files []ruleinventory.Entry) string {
			for _, f := range files {
				if f.Path == name {
					return f.SHA256
				}
			}
			return ""
		}
		if lookup(base.Files) != lookup(m.Files) {
			return fmt.Errorf("%w: %s changed", ErrPrerequisite, name)
		}
	}
	return nil
}

// assemble verifies every transmitted byte and fills only verified unchanged
// files from the base. Removed paths never enter the complete candidate.
func (e *Engine) assemble(p Plan, dir string, base *rulepackage.Manifest, setup bool) (rulepackage.Manifest, string, error) {
	var m rulepackage.Manifest
	stage, err := e.Stage(p.DeploymentID)
	if err != nil {
		return m, "", err
	}
	if p.RollbackOf != "" {
		target, err := e.Receipt(p.RollbackOf)
		if err != nil {
			return m, "", err
		}
		if target.RuleID != p.RuleID || target.State != Verified {
			return m, "", errors.New("rollback requires a verified target for this Rule")
		}
		_, m, err = e.installed(p.RuleID, target.Entry())
		if err != nil {
			return m, "", err
		}
	} else {
		m, err = rulepackage.ReadManifest(stage)
		if err != nil {
			return m, "", err
		}
	}
	if p.RuleID != m.RuleID || p.ManifestSHA256 != ManifestHash(m) {
		return m, "", errors.New("candidate differs from the reviewed manifest")
	}
	diff, err := rulepackage.Compare(base, m)
	if err != nil {
		return m, "", err
	}
	if setup {
		if p.RollbackOf != "" || !IsObservationSetup(diff) {
			return m, "", fmt.Errorf("%w: expected only first-time Evidence and Visual Log additions", ErrPrerequisite)
		}
	} else if err = requireCompatible(base, m); err != nil {
		return m, "", err
	}
	if diff.NoOp || p.RollbackOf != "" {
		return m, "", err
	}
	changed := map[string]bool{}
	for _, name := range append(diff.Added, diff.Changed...) {
		changed[name] = true
	}
	expected := []ruleinventory.Entry{}
	for _, file := range m.Files {
		if changed[file.Path] {
			expected = append(expected, file)
		}
	}
	delta, err := ruleinventory.Scan(context.Background(), filepath.Join(stage, "delta"), true, nil)
	if err != nil {
		return m, "", err
	}
	if !slices.Equal(expected, delta.Entries) {
		return m, "", errors.New("uploaded delta differs from reviewed inventory")
	}
	for _, file := range m.Files {
		if changed[file.Path] {
			continue
		}
		data, err := ruleinventory.Read(dir, file.Path, file.Size)
		if err != nil {
			return m, "", err
		}
		delta.Data[file.Path] = data
	}
	temp := filepath.Join(e.meta, "work", p.DeploymentID)
	if err = rulepackage.WritePayload(temp, m, delta.Data); err != nil {
		return m, "", err
	}
	if err = e.validate(temp, m); err != nil {
		return m, "", err
	}
	return m, temp, nil
}

func (e *Engine) place(temp string, m rulepackage.Manifest) error {
	versions, err := rulefs.EnsureDir(e.root, m.RuleID, "versions")
	if err != nil {
		return err
	}
	dest := filepath.Join(versions, m.Generation)
	if _, err = os.Lstat(dest); errors.Is(err, os.ErrNotExist) {
		if temp == "" {
			return errors.New("retained Rule version missing")
		}
		if err = os.Rename(temp, dest); err == nil {
			return nil
		}
		// A competing writer may have installed the same bytes.
		if _, statErr := os.Lstat(dest); statErr != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	return e.validate(dest, m)
}

func (e *Engine) hook(point string) error {
	if e.fault != nil {
		return e.fault(point)
	}
	return nil
}

func (e *Engine) commit(r *Receipt) error {
	lock, err := e.lock()
	if err != nil {
		return err
	}
	defer lock.Close()
	idx, err := rules.ReadIndex(e.root)
	if err != nil {
		return err
	}
	if Identity(idx.Rules[r.RuleID]) != r.Base {
		return ErrConflict
	}
	r.InstalledAt = time.Now().UTC()
	idx.Rules[r.RuleID] = r.Entry()
	if err = CheckGlobal(e.root, idx); err != nil {
		return err
	}
	if err = e.receipt(r, Prepared, ""); err != nil {
		return err
	}
	if err = e.hook("before-index"); err != nil {
		return err
	}
	if err = rulefs.WriteJSON(filepath.Join(e.root, rules.ActiveFile), idx); err != nil {
		return err
	}
	if err = e.hook("after-index"); err != nil {
		return err
	}
	return e.receipt(r, Activated, "")
}

// Apply is idempotent by transaction ID. A retry inspects the receipt instead
// of replaying the operation. The lock serializes only this transaction.
func (e *Engine) Apply(p Plan) (Receipt, error) {
	return e.apply(p, false)
}

// IsObservationSetup excludes replacements, removals and all Action changes.
// No existing observer can be bound to a Rule missing both configurations.
func IsObservationSetup(d rulepackage.Diff) bool {
	return d.Base != "" && len(d.Removed) == 0 && len(d.Changed) == 0 && slices.Equal(d.Added, []string{rulepackage.EvidenceConfig, rulepackage.VisualLogConfig})
}

// SetupObservation provisions an unconfigured Rule during runtime maintenance.
func (e *Engine) SetupObservation(p Plan) (Receipt, error) {
	return e.apply(p, true)
}

func (e *Engine) apply(p Plan, setup bool) (Receipt, error) {
	r := Receipt{Plan: p, InstalledAt: time.Now().UTC()}
	if err := p.Validate(); err != nil {
		return r, err
	}
	claim, err := rulefs.Lock(filepath.Join(e.meta, "locks"), p.DeploymentID, true, true)
	if err != nil {
		return r, err
	}
	defer claim.Close()
	if known, err := e.Receipt(p.DeploymentID); err == nil {
		if known.Plan != p {
			return r, errors.New("deployment ID already used for another plan")
		}
		return e.resume(known)
	} else if !errors.Is(err, os.ErrNotExist) {
		return r, err
	}
	fail := func(cause error) (Receipt, error) {
		state := Failed
		if errors.Is(cause, ErrConflict) {
			state = Conflict
		}
		err := e.receipt(&r, state, "pre_activation_failed")
		return r, errors.Join(cause, err)
	}
	dir, base, err := e.base(p)
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(filepath.Join(e.meta, "work", p.DeploymentID))
	m, temp, err := e.assemble(p, dir, base, setup)
	if err != nil {
		return fail(err)
	}
	if m.Generation == p.Base.Generation {
		return Receipt{Plan: p, State: "UNCHANGED", Generation: m.Generation, Source: m.Source}, nil
	}
	r.Generation = m.Generation
	r.Source = m.Source
	lease, err := rulefs.Lock(filepath.Join(e.meta, "leases"), m.Generation, false, true)
	if err != nil {
		return fail(err)
	}
	defer lease.Close()
	if err = e.remember(p, m); err != nil {
		return fail(err)
	}
	if err = e.place(temp, m); err != nil {
		return fail(err)
	}
	r.Validation = true
	if err = e.hook("ready"); err != nil {
		return fail(err)
	}
	if err = e.commit(&r); err != nil {
		if r.State == Prepared || r.State == Activated {
			return r, fmt.Errorf("reconcile transaction %s: %w", p.DeploymentID, err)
		}
		return fail(err)
	}
	return e.resume(r)
}
