package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/qoli/WindowsAgent/internal/ruledeploy"
	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rulepackage"
	"github.com/qoli/WindowsAgent/internal/rules"
)

type outcome struct {
	ReconciliationID string `json:"reconciliationId,omitempty"`
	InvocationID     string `json:"invocationId,omitempty"`
	DeploymentID     string `json:"deploymentId,omitempty"`
	State            string `json:"state,omitempty"`
	Result           any    `json:"result,omitempty"`
}

func invoke(r remote, op, id, tx, digest string) (outcome, error) {
	v := outcome{DeploymentID: tx}
	inv, err := r.invoke(op, id, tx, digest, &v.Result)
	v.InvocationID = inv
	var failure *installerError
	if errors.As(err, &failure) && failure.receipt.DeploymentID != "" {
		v.Result, v.State = failure.receipt, failure.receipt.State
	}
	return v, err
}

func prepare(o options) (any, error) {
	if o.installer == "" {
		return nil, errors.New("migrate requires --installer PATH to a reviewed Windows build")
	}
	exe, err := os.ReadFile(o.installer)
	if err != nil {
		return nil, err
	}
	if len(exe) < 2 || string(exe[:2]) != "MZ" || len(exe) > 64<<20 {
		return nil, errors.New("invalid installer binary")
	}
	tx, err := ruledeploy.ID()
	if err != nil {
		return nil, err
	}
	m := ruledeploy.Migration{ID: tx, Rules: map[string]string{}}
	files := map[string][]byte{installer: exe}
	entries, err := os.ReadDir(o.root)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		o.id = entry.Name()
		c, _, err := build(o)
		if err != nil {
			return nil, err
		}
		data, err := json.Marshal(c.Manifest)
		if err != nil {
			return nil, err
		}
		files[o.id+"/manifest.json"] = data
		files[o.id+"/rule.json"] = c.Files["rule.json"]
		m.Rules[o.id] = ruleinventory.Hash(data)
	}
	data, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	files["migration.json"] = data
	r, err := connect(true)
	if err != nil {
		return nil, err
	}
	if err = r.upload(tx, files, true); err != nil {
		return nil, err
	}
	copy, err := r.get(metadata + "staging/" + tx + "/" + installer)
	if err != nil {
		return nil, err
	}
	if ruleinventory.Hash(copy) != ruleinventory.Hash(exe) {
		return nil, errors.New("staged installer identity mismatch")
	}
	result, err := invoke(r, "prepare-migration", "", tx, ruleinventory.Hash(data))
	return map[string]any{"migration": result, "planSha256": ruleinventory.Hash(data), "installerSha256": ruleinventory.Hash(exe), "activated": false}, err
}

func writePlan(name string, p ruledeploy.Plan) error {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(p)
	return errors.Join(err, f.Close())
}

func remoteDiff(o options) (any, error) {
	var m rulepackage.Manifest
	var rep report
	var err error
	if o.candidate != "" {
		m, rep, err = frozen(o.candidate, o.id)
	} else {
		if o.plan != "" {
			return nil, errors.New("a deployment plan requires --candidate DIR")
		}
		var c rulepackage.Candidate
		c, rep, err = build(o)
		m = c.Manifest
	}
	if err != nil {
		return nil, err
	}
	statuses, err := inspect(m.RuleID)
	if err != nil {
		return nil, err
	}
	base := ruledeploy.Identity(statuses[m.RuleID].Activation)
	var previous *rulepackage.Manifest
	if base.Generation == m.Generation {
		previous = &m
	} else if base.Generation != "" {
		r, err := connect(false)
		if err != nil {
			return nil, err
		}
		observed, manifest, err := r.base(m.RuleID)
		if err != nil {
			return nil, err
		}
		if base != observed {
			return nil, ruledeploy.ErrConflict
		}
		previous = manifest
	}
	diff, err := rulepackage.Compare(previous, m)
	if err != nil {
		return nil, err
	}
	rep.Diff = &diff
	result := map[string]any{"candidate": rep, "base": base}
	if !diff.NoOp && o.plan != "" {
		tx, err := ruledeploy.ID()
		if err != nil {
			return nil, err
		}
		plan := ruledeploy.Plan{RuleID: o.id, DeploymentID: tx, ManifestSHA256: ruledeploy.ManifestHash(m), Base: base}
		if err = writePlan(o.plan, plan); err != nil {
			return nil, err
		}
		result["plan"] = plan
	}
	return result, nil
}

func deploy(o options) (any, error) {
	var p ruledeploy.Plan
	var m rulepackage.Manifest
	var err error
	if o.command == "deploy" {
		if o.candidate == "" || o.plan == "" {
			return nil, errors.New("deploy requires --candidate DIR and --plan FILE from diff")
		}
		if err = rulefs.ReadJSON(o.plan, 64<<10, &p); err != nil {
			return nil, err
		}
		if err = p.Validate(); err != nil {
			return nil, err
		}
		if p.RuleID != o.id || p.RollbackOf != "" {
			return nil, errors.New("unexpected plan identity or operation")
		}
		m, _, err = frozen(o.candidate, o.id)
		if err != nil {
			return nil, err
		}
		if p.ManifestSHA256 != ruledeploy.ManifestHash(m) {
			return nil, errors.New("frozen candidate differs from plan")
		}
	} else if !rules.ValidDeploymentID(o.to) {
		return nil, errors.New("rollback requires --to DEPLOYMENT_ID")
	}
	r, err := connect(false)
	if err != nil {
		return nil, err
	}
	base, previous, err := r.base(o.id)
	if err != nil {
		return nil, err
	}
	if o.command == "rollback" {
		m, err = r.manifest(o.id, o.to)
		if err != nil {
			return nil, err
		}
		tx, err := ruledeploy.ID()
		if err != nil {
			return nil, err
		}
		p = ruledeploy.Plan{RuleID: o.id, DeploymentID: tx, Base: base, ManifestSHA256: ruledeploy.ManifestHash(m), RollbackOf: o.to}
	} else if p.Base != base {
		return nil, ruledeploy.ErrConflict
	}
	diff, err := rulepackage.Compare(previous, m)
	if err != nil {
		return nil, err
	}
	if diff.NoOp {
		return outcome{State: "UNCHANGED", DeploymentID: base.DeploymentID, Result: diff}, nil
	}
	plan, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{"plan.json": plan}
	if p.RollbackOf == "" {
		raw, err := json.Marshal(m)
		if err != nil {
			return nil, err
		}
		files["manifest.json"] = raw
		for _, name := range append(diff.Added, diff.Changed...) {
			data, err := ruleinventory.Read(filepath.Join(o.candidate, "payload"), name, ruleinventory.MaxBytes)
			if err != nil {
				return nil, err
			}
			files["delta/"+name] = data
		}
	}
	operation := "apply"
	if o.installer != "" {
		if !ruledeploy.IsObservationSetup(diff) {
			return nil, errors.New("observation setup requires adding only Evidence and Visual Log to an installed Rule")
		}
		exe, err := ruleinventory.Read(filepath.Dir(o.installer), filepath.Base(o.installer), 64<<20)
		if err != nil {
			return nil, err
		}
		if len(exe) < 2 || string(exe[:2]) != "MZ" {
			return nil, errors.New("invalid installer binary")
		}
		files[installer] = exe
		operation = "setup-observation"
	}
	if err = r.upload(p.DeploymentID, files, false); err != nil {
		return nil, err
	}
	if o.installer != "" {
		staged, err := r.get(metadata + "staging/" + p.DeploymentID + "/" + installer)
		if err != nil {
			return nil, err
		}
		if ruleinventory.Hash(staged) != ruleinventory.Hash(files[installer]) {
			return nil, errors.New("staged installer identity mismatch")
		}
	}
	result := outcome{DeploymentID: p.DeploymentID}
	var receipt ruledeploy.Receipt
	result.InvocationID, err = r.invoke(operation, p.RuleID, p.DeploymentID, ruleinventory.Hash(plan), &receipt)
	if err != nil {
		var failure *installerError
		if errors.As(err, &failure) {
			result.Result, result.State = failure.receipt, failure.receipt.State
			if result.State != ruledeploy.Prepared && result.State != ruledeploy.Activated {
				return result, err
			}
		}
		// An execution failure may conceal a committed transaction. Never resubmit.
		check, checkErr := invoke(r, "reconcile", "", p.DeploymentID, "")
		if checkErr != nil {
			return result, fmt.Errorf("%w; reconcile %s: %v", err, p.DeploymentID, checkErr)
		}
		result.ReconciliationID = check.InvocationID
		raw, marshalErr := json.Marshal(check.Result)
		if marshalErr != nil {
			return result, marshalErr
		}
		if err = json.Unmarshal(raw, &receipt); err != nil {
			return result, err
		}
	}
	if receipt.State != ruledeploy.Verified || receipt.Plan != p || receipt.Generation != m.Generation || !receipt.LiveVerified {
		return result, errors.New("unverified publication")
	}
	current, err := r.index()
	if err != nil {
		return result, err
	}
	if ruledeploy.Identity(current.Rules[o.id]) != ruledeploy.Identity(receipt.Entry()) {
		return result, ruledeploy.ErrConflict
	}
	result.Result = receipt
	result.State = receipt.State
	return result, nil
}
