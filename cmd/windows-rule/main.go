// Command windows-rule builds, checks and compares executable workspaces.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/qoli/WindowsAgent/internal/actioncheck"
	"github.com/qoli/WindowsAgent/internal/ruledeploy"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rulepackage"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/ruleworkspace"
)

type options struct {
	command, id, root, out, base, candidate, installer, plan, to, tx string
	all, json                                                        bool
}

func parse(args []string) (options, error) {
	var o options
	if len(args) == 0 {
		return o, errors.New("usage: windows-rule list|status|skills|check|build|diff|deploy|verify|history|rollback|reconcile|migrate <exe> [options]")
	}
	o.command = args[0]
	args = args[1:]
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		o.id = args[0]
		args = args[1:]
	}
	fs := flag.NewFlagSet(o.command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.root, "rules-dir", "Rules", "workspace root")
	fs.BoolVar(&o.json, "json", false, "emit JSON (default)")
	switch o.command {
	case "check":
		fs.BoolVar(&o.all, "all", false, "check every workspace")
	case "build":
		fs.StringVar(&o.out, "out", "", "new candidate directory")
	case "diff":
		fs.StringVar(&o.candidate, "candidate", "", "review a frozen candidate")
		fs.StringVar(&o.plan, "plan", "", "write new deployment plan")
		fs.StringVar(&o.base, "base", "", "compare against an existing build")
	case "verify":
		fs.StringVar(&o.candidate, "candidate", "", "verify a frozen build locally")
	case "deploy":
		fs.StringVar(&o.installer, "observation-installer", "", "stage a reviewed installer only for first-time observation setup")
		fs.StringVar(&o.candidate, "candidate", "", "frozen candidate directory")
		fs.StringVar(&o.plan, "plan", "", "reviewed plan from diff")
	case "migrate":
		fs.StringVar(&o.installer, "installer", "", "prepare a coordinated upgrade")
	case "rollback":
		fs.StringVar(&o.to, "to", "", "retained deployment ID")
	case "reconcile":
		fs.StringVar(&o.tx, "transaction", "", "submitted deployment ID")
	case "skills", "history", "status", "list":
	default:
		return o, fmt.Errorf("unknown windows-rule command %q", o.command)
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	noID := o.command == "list" || o.all || o.command == "migrate" || o.command == "reconcile"
	if fs.NArg() != 0 || noID == (o.id != "") {
		return o, errors.New("select exactly one executable or check --all")
	}
	if !noID && !rulepackage.ValidID(o.id) {
		return o, errors.New("expected a single executable name")
	}
	if o.command == "reconcile" && !rules.ValidDeploymentID(o.tx) {
		return o, errors.New("reconcile requires --transaction DEPLOYMENT_ID")
	}
	var err error
	o.root, err = filepath.Abs(o.root)
	return o, err
}

type report struct {
	RuleID           string             `json:"ruleId"`
	Generation       string             `json:"generation"`
	Source           rulepackage.Source `json:"source"`
	Files            int                `json:"fileCount"`
	Validation       actioncheck.Result `json:"validation"`
	WorkspaceChanges []string           `json:"workspaceChanges,omitempty"`
	Candidate        string             `json:"candidate,omitempty"`
	ManifestSHA256   string             `json:"manifestSha256,omitempty"`
	Diff             *rulepackage.Diff  `json:"diff,omitempty"`
}

func summary(m rulepackage.Manifest, v actioncheck.Result) report {
	return report{RuleID: m.RuleID, Generation: m.Generation, Source: m.Source, Files: len(m.Files), Validation: v}
}

func build(o options) (rulepackage.Candidate, report, error) {
	var c rulepackage.Candidate
	var r report
	w, err := ruleworkspace.Open(o.root, o.id)
	if err != nil {
		return c, r, err
	}
	dir := filepath.Join(o.root, w.ID)
	src, changes, err := ruleworkspace.Provenance(dir)
	if err != nil {
		return c, r, err
	}
	c, validation, err := rulepackage.Build(dir, w.ID, src)
	if err != nil {
		return c, r, err
	}
	r = summary(c.Manifest, validation)
	r.WorkspaceChanges = changes
	return c, r, nil
}

func frozen(dir, id string) (rulepackage.Manifest, report, error) {
	var m rulepackage.Manifest
	var r report
	abs, err := filepath.Abs(dir)
	if err != nil {
		return m, r, err
	}
	data, err := ruleinventory.Read(abs, "manifest.json", 8<<20)
	if err != nil {
		return m, r, err
	}
	m, err = rulepackage.ParseManifest(data)
	if err != nil {
		return m, r, err
	}
	if m.RuleID != id {
		return m, r, errors.New("candidate Rule ID differs")
	}
	v, err := rulepackage.Verify(filepath.Join(abs, "payload"), m)
	if err != nil {
		return m, r, err
	}
	r = summary(m, v)
	r.Candidate = dir
	r.ManifestSHA256 = ruleinventory.Hash(data)
	return m, r, nil
}

func run(o options) (any, error) {
	switch o.command {
	case "list", "status":
		remote, err := inspect(o.id)
		if err != nil {
			return nil, err
		}
		return compareWorkspaces(o, remote)
	case "migrate":
		return prepare(o)
	case "deploy", "rollback":
		return deploy(o)
	case "diff":
		if o.base == "" {
			return remoteDiff(o)
		}
		if o.candidate != "" || o.plan != "" {
			return nil, errors.New("local --base excludes remote planning flags")
		}
	case "history", "verify", "reconcile":
		if o.candidate == "" {
			r, err := connect(false)
			if err != nil {
				return nil, err
			}
			return invoke(r, o.command, o.id, o.tx, "")
		}
	}
	if o.command == "skills" {
		return ruleworkspace.Open(o.root, o.id)
	}
	if o.all {
		entries, err := os.ReadDir(o.root)
		if err != nil {
			return nil, err
		}
		result := []report{}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			o.id = e.Name()
			_, r, err := build(o)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", o.id, err)
			}
			result = append(result, r)
		}
		if len(result) == 0 {
			return nil, errors.New("no Rule workspaces")
		}
		v, err := actioncheck.Check(o.root)
		if err != nil {
			return nil, err
		}
		if !v.Valid {
			return nil, fmt.Errorf("invalid Rule set: %v", v.Issues)
		}
		return result, nil
	}
	if o.command == "verify" {
		_, r, err := frozen(o.candidate, o.id)
		return r, err
	}
	c, r, err := build(o)
	if err != nil {
		return nil, err
	}
	switch o.command {
	case "build":
		if o.out == "" {
			return nil, errors.New("build requires --out NEW_DIR")
		}
		if err = c.Write(o.out); err != nil {
			return nil, err
		}
		data, err := os.ReadFile(filepath.Join(o.out, "manifest.json"))
		if err != nil {
			return nil, err
		}
		r.Candidate = o.out
		r.ManifestSHA256 = ruleinventory.Hash(data)
	case "diff":
		previous, _, err := frozen(o.base, c.Manifest.RuleID)
		if err != nil {
			return nil, err
		}
		diff, err := rulepackage.Compare(&previous, c.Manifest)
		if err != nil {
			return nil, err
		}
		r.Diff = &diff
	}
	return r, nil
}

func main() {
	o, err := parse(os.Args[1:])
	var result any
	if err == nil {
		result, err = run(o)
	}
	if err != nil {
		code := "windows_rule_failed"
		if errors.Is(err, ruledeploy.ErrConflict) {
			code = "rule_deployment_conflict"
		}
		if errors.Is(err, ruledeploy.ErrPrerequisite) {
			code = "rule_prerequisite_failed"
		}
		json.NewEncoder(os.Stdout).Encode(map[string]any{"error": map[string]string{"code": code, "message": err.Error()}, "result": result})
		os.Exit(1)
	}
	enc := json.NewEncoder(os.Stdout)
	if !o.json {
		enc.SetIndent("", "  ")
	}
	if err = enc.Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
