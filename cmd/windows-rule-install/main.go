// Command windows-rule-install performs a single bounded local transaction.
// It opens no listener and accepts no caller-specified filesystem root.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/qoli/WindowsAgent/internal/ruledeploy"
	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
)

func installation(exe, op, tx string) (string, error) {
	dir := filepath.Dir(exe)
	if !strings.EqualFold(filepath.Base(exe), "windows-rule-install.exe") {
		return "", errors.New("invalid installer name")
	}
	if op == "prepare-migration" || op == "check-migration" || op == "setup-observation" {
		staging := filepath.Dir(dir)
		meta := filepath.Dir(staging)
		if !rules.ValidDeploymentID(tx) || filepath.Base(dir) != tx || filepath.Base(staging) != "staging" || filepath.Base(meta) != "RuleDeployments" {
			return "", errors.New("invalid migration staging location")
		}
		return filepath.Dir(meta), nil
	}
	if !strings.EqualFold(filepath.Base(dir), "bin") {
		return "", errors.New("installer must run from the configured Capture binary directory")
	}
	return filepath.Dir(dir), nil
}

func execute(exe, op, id, tx, digest string) (any, error) {
	root, err := installation(exe, op, tx)
	if err != nil {
		return nil, err
	}
	if err = ruleinventory.Directory(filepath.Join(root, "bin")); err != nil {
		return nil, err
	}
	if _, err = os.Stat(filepath.Join(root, "bin", "windows-capture-agent.exe")); err != nil {
		return nil, err
	}
	e, err := ruledeploy.Open(root)
	if err != nil {
		return nil, err
	}
	e.Prerequisites = e.CheckPrerequisites
	e.ReadBack = e.CheckLive
	dir := filepath.Join(root, "Rules")
	switch op {
	case "init":
		// Bootstrap an empty installation. Never adopt a loose workspace tree.
		if _, err = os.Lstat(filepath.Join(dir, rules.ActiveFile)); errors.Is(err, os.ErrNotExist) {
			entries, err := os.ReadDir(dir)
			if err != nil {
				return nil, err
			}
			if len(entries) != 0 {
				return nil, errors.New("nonempty unversioned Rules require coordinated migration")
			}
			if err = rulefs.WriteJSON(filepath.Join(dir, rules.ActiveFile), rules.EmptyIndex()); err != nil {
				return nil, err
			}
		}
		return rules.ReadIndex(dir)
	case "prepare-migration", "check-migration":
		return e.PrepareMigration(tx, digest, op == "check-migration")
	case "verify-migration":
		return e.VerifyMigration(tx, digest)
	case "reconcile":
		return e.Reconcile(tx)
	case "history":
		return e.History(id)
	case "verify":
		if !rules.ValidID(id) {
			return nil, errors.New("invalid Rule ID")
		}
		idx, err := rules.ReadIndex(dir)
		if err != nil {
			return nil, err
		}
		actual, ok := idx.Rules[id]
		if !ok {
			return nil, errors.New("Rule is not installed")
		}
		return actual, e.Verify(id, ruledeploy.Identity(actual))
	case "apply", "setup-observation":
		stage, err := e.Stage(tx)
		if err != nil {
			return nil, err
		}
		b, err := ruleinventory.Read(stage, "plan.json", 64<<10)
		if err != nil {
			return nil, err
		}
		if ruleinventory.Hash(b) != digest {
			return nil, errors.New("staged deployment plan changed")
		}
		var p ruledeploy.Plan
		if err = rulefs.DecodeJSON(b, &p); err != nil {
			return nil, err
		}
		if p.DeploymentID != tx || p.RuleID != id {
			return nil, errors.New("staging identity mismatch")
		}
		if op == "setup-observation" {
			// The staged installer is executing from this directory. Retain it with the plan.
			return e.SetupObservation(p)
		}
		receipt, err := e.Apply(p)
		if err != nil {
			return receipt, err
		}
		if receipt.State == ruledeploy.Verified {
			if err = ruleinventory.Directory(stage); err != nil {
				return receipt, err
			}
			if err = os.RemoveAll(stage); err != nil {
				return receipt, fmt.Errorf("verified deployment, staging cleanup failed: %w", err)
			}
			if err = e.Collect(id, 12); err != nil {
				return receipt, fmt.Errorf("verified deployment, retention failed: %w", err)
			}
		}
		return receipt, nil
	default:
		return nil, errors.New("unknown operation")
	}
}

func main() {
	op := flag.String("operation", "", "bounded installer operation")
	id := flag.String("rule", "", "canonical Rule ID")
	tx := flag.String("transaction", "", "transaction ID")
	digest := flag.String("sha256", "", "expected SHA-256 of the plan")
	flag.Parse()
	var result any
	exe, err := os.Executable()
	if err == nil && flag.NArg() != 0 {
		err = errors.New("unexpected arguments")
	}
	if err == nil {
		result, err = execute(exe, *op, *id, *tx, *digest)
	}
	if err != nil {
		code := "rule_install_failed"
		if errors.Is(err, ruledeploy.ErrConflict) {
			code = "rule_deployment_conflict"
		}
		if errors.Is(err, ruledeploy.ErrPrerequisite) {
			code = "rule_prerequisite_failed"
		}
		json.NewEncoder(os.Stdout).Encode(map[string]any{"error": map[string]string{"code": code, "message": err.Error()}, "result": result})
		os.Exit(1)
	}
	if err = json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
