package ruledeploy

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rulepackage"
	"github.com/qoli/WindowsAgent/internal/rules"
)

// Migration describes an entire reviewed legacy installation. Each Rule
// receives an individual deployment ID and receipt.
type Migration struct {
	ID    string            `json:"migrationId"`
	Rules map[string]string `json:"manifests"`
}

type MigrationResult struct {
	ID          string                      `json:"migrationId"`
	IndexSHA256 string                      `json:"indexSha256"`
	Rules       map[string]rules.Activation `json:"rules"`
}

func (e *Engine) migration(tx, digest string) (Migration, string, error) {
	var request Migration
	stage, err := e.Stage(tx)
	if err != nil {
		return request, "", err
	}
	b, err := ruleinventory.Read(stage, "migration.json", 1<<20)
	if err != nil {
		return request, "", err
	}
	if ruleinventory.Hash(b) != digest {
		return request, "", errors.New("migration plan hash mismatch")
	}
	if err = rulefs.DecodeJSON(b, &request); err != nil {
		return request, "", err
	}
	if request.ID != tx || request.Rules == nil {
		return request, "", errors.New("invalid migration plan")
	}
	return request, stage, nil
}

// PrepareMigration does not change Rules. The binary deployment coordinator
// switches the complete tree only while all old readers are stopped.
func (e *Engine) PrepareMigration(tx, digest string, recheck bool) (MigrationResult, error) {
	var result MigrationResult
	request, stage, err := e.migration(tx, digest)
	if err != nil {
		return result, err
	}
	legacy, err := os.ReadDir(e.root)
	if err != nil {
		return result, err
	}
	var ids []string
	for _, d := range legacy {
		if d.Name() == rules.AgentsFilename && !d.IsDir() {
			continue
		}
		if !d.IsDir() || !rules.ValidID(d.Name()) || !ruleinventory.ValidHash(request.Rules[d.Name()]) {
			return result, fmt.Errorf("unexpected legacy member: %s", d.Name())
		}
		ids = append(ids, d.Name())
	}
	if len(request.Rules) != len(ids) {
		return result, errors.New("legacy Rule set differs from the requested migration")
	}
	parent, err := rulefs.EnsureDir(e.meta, "migrations", tx)
	if err != nil {
		return result, err
	}
	next := filepath.Join(parent, "next")
	idx := rules.EmptyIndex()
	if recheck {
		idx, err = rules.ReadIndex(next)
		if err != nil {
			return result, err
		}
		if len(idx.Rules) != len(ids) {
			return result, errors.New("changed prepared index")
		}
	} else if err = os.Mkdir(next, 0700); err != nil {
		return result, err
	}
	var receipts []Receipt
	manifests := map[string]rulepackage.Manifest{}
	for _, id := range ids {
		m, err := rulepackage.ReadManifest(filepath.Join(stage, id))
		if err != nil {
			return result, err
		}
		if m.RuleID != id || ManifestHash(m) != request.Rules[id] {
			return result, errors.New("migration inventory mismatch")
		}
		desc, err := ruleinventory.Read(stage, id+"/rule.json", 64<<10)
		if err != nil {
			return result, err
		}
		files, err := rulepackage.ProjectLegacy(filepath.Join(e.root, id), desc, m)
		if err != nil {
			return result, fmt.Errorf("migrate %s: %w", id, err)
		}
		if !recheck {
			versions, err := rulefs.EnsureDir(next, id, "versions")
			if err != nil {
				return result, err
			}
			if err = rulepackage.WritePayload(filepath.Join(versions, m.Generation), m, files); err != nil {
				return result, err
			}
			deployment, err := ID()
			if err != nil {
				return result, err
			}
			r := Receipt{Plan: Plan{DeploymentID: deployment, RuleID: id, ManifestSHA256: ManifestHash(m)}, Generation: m.Generation, Source: m.Source, InstalledAt: time.Now().UTC(), Restarted: true, Validation: true}
			manifests[id] = m
			receipts = append(receipts, r)
			idx.Rules[id] = r.Entry()
		}
		a := idx.Rules[id]
		if a.Generation != m.Generation || a.Source != m.Source {
			return result, errors.New("prepared identity differs from plan")
		}
		if recheck {
			r, err := e.Receipt(a.DeploymentID)
			if err != nil {
				return result, err
			}
			stored, err := e.inventory(a.DeploymentID)
			if err != nil {
				return result, err
			}
			if r.State != Prepared || !r.Restarted || r.RuleID != id || r.Entry() != a ||
				r.ManifestSHA256 != request.Rules[id] || ManifestHash(stored) != r.ManifestSHA256 {
				return result, errors.New("prepared receipt differs from reviewed plan")
			}
		}
		dir, err := rules.VersionDir(next, id, a.Generation)
		if err != nil {
			return result, err
		}
		if err = e.validate(dir, m); err != nil {
			return result, err
		}
	}
	if err = CheckGlobal(next, idx); err != nil {
		return result, err
	}
	if !recheck {
		for _, r := range receipts {
			if err = e.remember(r.Plan, manifests[r.RuleID]); err != nil {
				return result, err
			}
			if err = e.receipt(&r, Prepared, ""); err != nil {
				return result, err
			}
		}
		if err = rulefs.WriteJSON(filepath.Join(next, rules.ActiveFile), idx); err != nil {
			return result, err
		}
	}
	b, err := ruleinventory.Read(next, rules.ActiveFile, 1<<20)
	if err != nil {
		return result, err
	}
	return MigrationResult{ID: tx, IndexSHA256: ruleinventory.Hash(b), Rules: idx.Rules}, nil
}

// VerifyMigration leaves whole-installation rollback to the coordinator.
// Rolling back a single Rule here would leave mixed binary/descriptor formats.
func (e *Engine) VerifyMigration(tx, digest string) (MigrationResult, error) {
	var result MigrationResult
	b, err := ruleinventory.Read(e.root, rules.ActiveFile, 1<<20)
	if err != nil {
		return result, err
	}
	if !rules.ValidDeploymentID(tx) || ruleinventory.Hash(b) != digest {
		return result, errors.New("active migration identity mismatch")
	}
	idx, err := rules.ReadIndex(e.root)
	if err != nil {
		return result, err
	}
	var receipts []Receipt
	for id, a := range idx.Rules {
		r, err := e.Receipt(a.DeploymentID)
		if err != nil {
			return result, err
		}
		if !r.Restarted || r.RuleID != id || Identity(a) != Identity(r.Entry()) {
			return result, errors.New("migration receipt mismatch")
		}
		if err = e.Verify(id, Identity(a)); err != nil {
			return result, fmt.Errorf("verify migrated %s: %w", id, err)
		}
		receipts = append(receipts, r)
	}
	for _, r := range receipts {
		r.LiveVerified = true
		if err = e.receipt(&r, Verified, ""); err != nil {
			return result, err
		}
	}
	return MigrationResult{ID: tx, IndexSHA256: digest, Rules: idx.Rules}, nil
}
