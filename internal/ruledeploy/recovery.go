package ruledeploy

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
)

// Reconcile consults the durable index after a lost response or interruption.
// A failed activation cannot displace a newer writer during recovery.
func (e *Engine) Reconcile(tx string) (Receipt, error) {
	if !rules.ValidDeploymentID(tx) {
		return Receipt{}, errors.New("invalid deployment ID")
	}
	claim, err := rulefs.Lock(filepath.Join(e.meta, "locks"), tx, true, true)
	if err != nil {
		return Receipt{}, err
	}
	defer claim.Close()
	r, err := e.Receipt(tx)
	if err != nil {
		return r, err
	}
	return e.resume(r)
}

func (e *Engine) resume(r Receipt) (Receipt, error) {
	switch r.State {
	case Verified:
		return r, nil
	case Conflict, Superseded:
		return r, ErrConflict
	case Prepared, Activated, Unresolved:
	default:
		return r, fmt.Errorf("deployment %s ended in %s", r.DeploymentID, r.State)
	}
	idx, err := rules.ReadIndex(e.root)
	if err != nil {
		return r, err
	}
	current := Identity(idx.Rules[r.RuleID])
	if r.RecoveryID != "" {
		return e.recover(r)
	}
	if current != Identity(r.Entry()) {
		if current == r.Base {
			err = e.receipt(&r, Failed, "not_activated")
			return r, errors.Join(errors.New("activation did not commit"), err)
		}
		err = e.receipt(&r, Superseded, "active_entry_changed")
		return r, errors.Join(ErrConflict, err)
	}
	if err = e.Verify(r.RuleID, current); err != nil {
		restored, recoveryErr := e.recover(r)
		return restored, errors.Join(err, recoveryErr)
	}
	r.LiveVerified = true
	err = e.receipt(&r, Verified, "")
	return r, err
}

func (e *Engine) recover(r Receipt) (Receipt, error) {
	fail := func(cause error) (Receipt, error) {
		err := e.receipt(&r, Unresolved, "recovery_failed")
		return r, errors.Join(cause, err)
	}
	idx, err := rules.ReadIndex(e.root)
	if err != nil {
		return fail(err)
	}
	current := idx.Rules[r.RuleID]
	owned := current.DeploymentID == r.DeploymentID
	if !owned && (r.RecoveryID == "" || (current.DeploymentID != r.RecoveryID && !(r.Base == (Base{}) && current.DeploymentID == ""))) {
		err = e.receipt(&r, Superseded, "active_entry_changed")
		return r, errors.Join(ErrConflict, err)
	}
	if r.RecoveryID == "" {
		if r.RecoveryID, err = ID(); err != nil {
			return fail(err)
		}
		if err = e.receipt(&r, Unresolved, "restoring_selection"); err != nil {
			return r, err
		}
	}
	var restore Receipt
	if r.Base != (Base{}) {
		previous, err := e.Receipt(r.Base.DeploymentID)
		if err != nil {
			return fail(err)
		}
		if previous.RuleID != r.RuleID || previous.Generation != r.Base.Generation || previous.State != Verified {
			return fail(errors.New("invalid previous receipt"))
		}
		_, m, err := e.installed(r.RuleID, previous.Entry())
		if err != nil {
			return fail(err)
		}
		if owned {
			p := Plan{RuleID: r.RuleID, DeploymentID: r.RecoveryID, RollbackOf: previous.DeploymentID, Base: Identity(r.Entry()), ManifestSHA256: ManifestHash(m)}
			restore = Receipt{Plan: p, Generation: m.Generation, Source: m.Source, Validation: true, InstalledAt: time.Now().UTC()}
			if err = e.remember(p, m); err != nil {
				return fail(err)
			}
			if err = e.commit(&restore); err != nil {
				return fail(err)
			}
		} else {
			restore, err = e.Receipt(r.RecoveryID)
			if err != nil {
				return fail(err)
			}
		}
	} else if owned {
		if err = e.restoreAbsence(r); err != nil {
			return fail(err)
		}
	}
	if err = e.Verify(r.RuleID, Identity(restore.Entry())); err != nil {
		return fail(err)
	}
	if restore.DeploymentID != "" {
		restore.LiveVerified = true
		if err = e.receipt(&restore, Verified, ""); err != nil {
			return fail(err)
		}
	}
	err = e.receipt(&r, Recovered, "verification_failed")
	return r, errors.Join(errors.New("failed activation, recovery verified"), err)
}

func (e *Engine) restoreAbsence(r Receipt) error {
	lock, err := e.lock()
	if err != nil {
		return err
	}
	defer lock.Close()
	idx, err := rules.ReadIndex(e.root)
	if err != nil {
		return err
	}
	if Identity(idx.Rules[r.RuleID]) != Identity(r.Entry()) {
		return ErrConflict
	}
	delete(idx.Rules, r.RuleID)
	return rulefs.WriteJSON(filepath.Join(e.root, rules.ActiveFile), idx)
}

// Collect retains the latest receipts and at least two verified generations.
// Keep older pending work and all versions held by a live reader. Unknown
// files and installations are never candidates for removal.
func (e *Engine) Collect(id string, keep int) error {
	if keep < 2 {
		return errors.New("retain at least two verified deployments")
	}
	lock, err := e.lock()
	if err != nil {
		return err
	}
	defer lock.Close()
	index, err := rules.ReadIndex(e.root)
	if err != nil {
		return err
	}
	history, err := e.History(id)
	if err != nil {
		return err
	}
	retain := map[string]bool{index.Rules[id].DeploymentID: true}
	generations := map[string]bool{index.Rules[id].Generation: true}
	verified := map[string]bool{}
	for i, r := range history {
		if r.State == Verified && !verified[r.Generation] && len(verified) < 2 {
			verified[r.Generation] = true
			retain[r.DeploymentID] = true
		}
		if i < keep {
			retain[r.DeploymentID] = true
		}
		if r.State == Activated || r.State == Prepared || r.State == Unresolved {
			retain[r.DeploymentID] = true
			retain[r.RecoveryID] = true
			retain[r.Base.DeploymentID] = true
			retain[r.RollbackOf] = true
		}
	}
	for _, r := range history {
		if retain[r.DeploymentID] {
			generations[r.Generation] = true
		}
	}
	for _, r := range history {
		if retain[r.DeploymentID] {
			continue
		}
		if r.Validation && !generations[r.Generation] && ruleinventory.ValidHash(r.Generation) {
			lease, err := rulefs.Lock(filepath.Join(e.meta, "leases"), r.Generation, true, false)
			if errors.Is(err, rulefs.ErrBusy) {
				continue
			}
			if err != nil {
				return err
			}
			dir, err := rules.VersionDir(e.root, id, r.Generation)
			if err == nil {
				err = os.RemoveAll(dir)
			}
			lease.Close()
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		for _, folder := range []string{"receipts", "manifests"} {
			if err := os.Remove(filepath.Join(e.meta, folder, r.DeploymentID+".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
