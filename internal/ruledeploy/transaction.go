// Package ruledeploy implements one executable-scoped installation transaction.
// All destinations are derived from an installation root and checked identities.
package ruledeploy

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rulepackage"
	"github.com/qoli/WindowsAgent/internal/rules"
)

const (
	Prepared   = "PREPARED"
	Activated  = "ACTIVATED"
	Verified   = "VERIFIED"
	Failed     = "FAILED"
	Conflict   = "CONFLICT"
	Superseded = "SUPERSEDED"
	Recovered  = "RECOVERED"
	Unresolved = "UNRESOLVED"
)

var ErrConflict = errors.New("rule_deployment_conflict")

type Base struct {
	Generation   string `json:"generation"`
	DeploymentID string `json:"deploymentId"`
}

func Identity(a rules.Activation) Base { return Base{a.Generation, a.DeploymentID} }
func (b Base) valid() bool {
	return b == (Base{}) || (rules.ValidDeploymentID(b.DeploymentID) && ruleinventory.ValidHash(b.Generation))
}

type Plan struct {
	RuleID         string `json:"ruleId"`
	DeploymentID   string `json:"deploymentId"`
	Base           Base   `json:"base"`
	ManifestSHA256 string `json:"manifestSha256"`
	RollbackOf     string `json:"rollbackOf,omitempty"`
}

func ID() (string, error) {
	var b [16]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}

func (p Plan) Validate() error {
	if !rules.ValidID(p.RuleID) || !rules.ValidDeploymentID(p.DeploymentID) || !p.Base.valid() ||
		!ruleinventory.ValidHash(p.ManifestSHA256) || p.DeploymentID == p.Base.DeploymentID ||
		(p.RollbackOf != "" && (!rules.ValidDeploymentID(p.RollbackOf) || p.RollbackOf == p.DeploymentID)) {
		return errors.New("invalid Rule deployment plan")
	}
	return nil
}

// Receipt contains no machine paths, process inputs, or model data.
type Receipt struct {
	Plan
	Generation   string       `json:"generation,omitempty"`
	Source       rules.Source `json:"source"`
	InstalledAt  time.Time    `json:"installedAt"`
	UpdatedAt    time.Time    `json:"updatedAt"`
	State        string       `json:"state"`
	Validation   bool         `json:"validationPassed"`
	LiveVerified bool         `json:"liveVerified"`
	Restarted    bool         `json:"restarted"`
	RecoveryID   string       `json:"recoveryId,omitempty"`
	Reason       string       `json:"reason,omitempty"`
}

func (r Receipt) Entry() rules.Activation {
	return rules.Activation{Generation: r.Generation, DeploymentID: r.DeploymentID, InstalledAt: r.InstalledAt, Source: r.Source}
}

type Engine struct {
	root, meta string
	// Checks run before publication and again on the selected bytes.
	Prerequisites func(dir string, m rulepackage.Manifest) error
	ReadBack      func(id string, a rules.Activation) error
	// fault is only set by transaction tests.
	fault func(string) error
}

func Open(data string) (*Engine, error) {
	if !filepath.IsAbs(data) || filepath.Dir(data) == data {
		return nil, errors.New("expected an absolute bounded installation root")
	}
	root := filepath.Join(data, "Rules")
	if err := ruleinventory.Directory(root); err != nil {
		return nil, err
	}
	meta, err := rulefs.EnsureDir(data, "RuleDeployments")
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"staging", "receipts", "manifests", "leases", "locks", "work"} {
		if _, err := rulefs.EnsureDir(meta, name); err != nil {
			return nil, err
		}
	}
	return &Engine{root: root, meta: meta}, nil
}

func (e *Engine) lock() (*os.File, error) {
	return rulefs.Lock(filepath.Join(e.meta, "locks"), "active.lock", true, true)
}

func (e *Engine) Stage(id string) (string, error) {
	if !rules.ValidDeploymentID(id) {
		return "", errors.New("invalid staging transaction")
	}
	return filepath.Join(e.meta, "staging", id), nil
}

func (e *Engine) receipt(r *Receipt, state, reason string) error {
	if err := r.Plan.Validate(); err != nil {
		return err
	}
	r.State = state
	r.Reason = reason
	r.UpdatedAt = time.Now().UTC()
	return rulefs.WriteJSON(filepath.Join(e.meta, "receipts", r.DeploymentID+".json"), r)
}

func (e *Engine) Receipt(id string) (Receipt, error) {
	var r Receipt
	if !rules.ValidDeploymentID(id) {
		return r, errors.New("invalid deployment ID")
	}
	if err := rulefs.ReadJSON(filepath.Join(e.meta, "receipts", id+".json"), 64<<10, &r); err != nil {
		return r, err
	}
	if r.DeploymentID != id {
		return r, errors.New("receipt ID mismatch")
	}
	return r, r.Plan.Validate()
}

func (e *Engine) History(id string) ([]Receipt, error) {
	if !rules.ValidID(id) {
		return nil, errors.New("invalid Rule ID")
	}
	list, err := os.ReadDir(filepath.Join(e.meta, "receipts"))
	if err != nil {
		return nil, err
	}
	out := []Receipt{}
	for _, item := range list {
		if filepath.Ext(item.Name()) != ".json" {
			continue
		}
		r, err := e.Receipt(item.Name()[:len(item.Name())-5])
		if err != nil {
			return nil, err
		}
		if r.RuleID == id {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].InstalledAt.Equal(out[j].InstalledAt) {
			return out[i].DeploymentID > out[j].DeploymentID
		}
		return out[i].InstalledAt.After(out[j].InstalledAt)
	})
	return out, nil
}

func (e *Engine) inventory(tx string) (rulepackage.Manifest, error) {
	var m rulepackage.Manifest
	if !rules.ValidDeploymentID(tx) {
		return m, errors.New("invalid inventory identity")
	}
	b, err := ruleinventory.Read(filepath.Join(e.meta, "manifests"), tx+".json", 8<<20)
	if err != nil {
		return m, err
	}
	return rulepackage.ParseManifest(b)
}

func ManifestHash(m rulepackage.Manifest) string {
	data, _ := json.Marshal(m)
	return ruleinventory.Hash(data)
}

func (e *Engine) remember(p Plan, m rulepackage.Manifest) error {
	if m.RuleID != p.RuleID || ManifestHash(m) != p.ManifestSHA256 {
		return errors.New("inventory does not match reviewed plan")
	}
	if err := m.Validate(); err != nil {
		return err
	}
	return rulefs.WriteJSON(filepath.Join(e.meta, "manifests", p.DeploymentID+".json"), m)
}

func (e *Engine) validate(dir string, m rulepackage.Manifest) error {
	if _, err := rulepackage.Verify(dir, m); err != nil {
		return err
	}
	if e.Prerequisites != nil {
		return e.Prerequisites(dir, m)
	}
	return nil
}

func (e *Engine) installed(id string, a rules.Activation) (string, rulepackage.Manifest, error) {
	dir, err := rules.VersionDir(e.root, id, a.Generation)
	if err != nil {
		return "", rulepackage.Manifest{}, err
	}
	m, err := e.inventory(a.DeploymentID)
	if err != nil {
		return "", m, err
	}
	if m.RuleID != id || m.Generation != a.Generation || m.Source != a.Source {
		return "", m, errors.New("active Rule and inventory differ")
	}
	if err = e.validate(dir, m); err != nil {
		return "", m, err
	}
	return dir, m, nil
}

func (e *Engine) Verify(id string, expected Base) error {
	idx, err := rules.ReadIndex(e.root)
	if err != nil {
		return err
	}
	entry := idx.Rules[id]
	if Identity(entry) != expected {
		return ErrConflict
	}
	if expected != (Base{}) {
		if _, _, err = e.installed(id, entry); err != nil {
			return err
		}
	}
	if e.ReadBack != nil {
		if err = e.ReadBack(id, entry); err != nil {
			return fmt.Errorf("live Rule read-back: %w", err)
		}
	}
	idx, err = rules.ReadIndex(e.root)
	if err == nil && Identity(idx.Rules[id]) != expected {
		return ErrConflict
	}
	return err
}
