package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/ruledeploy"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rulepackage"
	"github.com/qoli/WindowsAgent/internal/rules"
)

const scripts = ".agents/skills/use-windows-pc/scripts/"
const metadata = "RuleDeployments/"
const installer = "windows-rule-install.exe"

type remote struct {
	Root      string `json:"root"`
	Versioned bool   `json:"versioned"`
	Installer bool   `json:"installer"`
}

type terminal struct {
	InvocationID string `json:"invocationId"`
	State        string `json:"state"`
	Output       struct {
		ExitCode *int `json:"exitCode"`
		Stdout   struct {
			Text string `json:"text"`
		} `json:"stdout"`
		Stderr struct {
			Text string `json:"text"`
		} `json:"stderr"`
	} `json:"output"`
}

func command(stdin io.Reader, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = stdin
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s failed: %w: %.1024s", filepath.Base(name), err, stderr.String())
	}
	return out, nil
}

type installerError struct {
	cause   error
	receipt ruledeploy.Receipt
}

func (e *installerError) Error() string { return e.cause.Error() }
func (e *installerError) Unwrap() error { return e.cause }

func completion(data []byte) (terminal, error) {
	var t terminal
	// ps1.sh prints the SFTP batch line before the terminal JSON document.
	lines := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
	if err := json.Unmarshal(lines[len(lines)-1], &t); err != nil {
		return t, err
	}
	if t.State != "COMPLETED" || t.InvocationID == "" || t.Output.ExitCode == nil {
		return t, errors.New("missing terminal Windows Execution result")
	}
	if *t.Output.ExitCode != 0 {
		var reply struct {
			Error  struct{ Code, Message string }
			Result ruledeploy.Receipt
		}
		if json.Unmarshal([]byte(t.Output.Stdout.Text), &reply) == nil && reply.Error.Code != "" {
			cause := errors.New(reply.Error.Message)
			switch reply.Error.Code {
			case "rule_deployment_conflict":
				cause = ruledeploy.ErrConflict
			case "rule_prerequisite_failed":
				cause = fmt.Errorf("%w: %s", ruledeploy.ErrPrerequisite, reply.Error.Message)
			}
			return t, &installerError{cause, reply.Result}
		}
		return t, fmt.Errorf("Windows Execution %s exited %d: %.1400s %.500s", t.InvocationID, *t.Output.ExitCode, t.Output.Stdout.Text, t.Output.Stderr.Text)
	}
	return t, nil
}

func connect(migrate bool) (remote, error) {
	var r remote
	b, err := command(nil, scripts+"ps1.sh", "scripts/windows-rule-location.ps1")
	if err != nil {
		return r, err
	}
	t, err := completion(b)
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal([]byte(t.Output.Stdout.Text), &r); err != nil {
		return r, err
	}
	r.Root = strings.ReplaceAll(r.Root, `\`, "/")
	if !regexp.MustCompile(`^[A-Za-z]:/[^/]+/`).MatchString(r.Root) || path.Clean(r.Root) != r.Root || strings.ContainsAny(r.Root, "\r\n\"*?[]") {
		return r, errors.New("invalid configured data directory")
	}
	if migrate && r.Versioned {
		return r, errors.New("already using versioned Rule storage")
	}
	if !migrate && (!r.Versioned || !r.Installer) {
		return r, errors.New("host requires coordinated v7 migration")
	}
	return r, nil
}

func transfer(batch string) error {
	_, err := command(strings.NewReader(batch), scripts+"sftp.sh", "-q", "-b", "-")
	return err
}

func (r remote) get(name string) ([]byte, error) {
	if err := ruleinventory.ValidatePath(name); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "rule-read-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	dst := filepath.Join(tmp, "file")
	if err = transfer(fmt.Sprintf("get %q %q\n", "/"+r.Root+"/"+name, dst)); err != nil {
		return nil, err
	}
	return ruleinventory.Read(tmp, "file", 64<<20)
}

func (r remote) index() (rules.Index, error) {
	b, err := r.get("Rules/active.json")
	if err != nil {
		return rules.Index{}, err
	}
	return rules.ParseIndex(b)
}

func (r remote) manifest(id, tx string) (rulepackage.Manifest, error) {
	if !rules.ValidDeploymentID(tx) {
		return rulepackage.Manifest{}, errors.New("invalid remote deployment ID")
	}
	b, err := r.get(metadata + "manifests/" + tx + ".json")
	if err != nil {
		return rulepackage.Manifest{}, err
	}
	m, err := rulepackage.ParseManifest(b)
	if err == nil && m.RuleID != id {
		return m, errors.New("inventory belongs to a different Rule")
	}
	return m, err
}

func (r remote) base(id string) (ruledeploy.Base, *rulepackage.Manifest, error) {
	idx, err := r.index()
	if err != nil {
		return ruledeploy.Base{}, nil, err
	}
	for other := range idx.Rules {
		if strings.EqualFold(id, other) && id != other {
			return ruledeploy.Base{}, nil, errors.New("noncanonical remote Rule ID")
		}
	}
	a, ok := idx.Rules[id]
	if !ok {
		return ruledeploy.Base{}, nil, nil
	}
	m, err := r.manifest(id, a.DeploymentID)
	if err == nil && (a.Generation != m.Generation || a.Source != m.Source) {
		err = errors.New("installed receipt and inventory disagree")
	}
	return ruledeploy.Identity(a), &m, err
}

// upload freezes all individual files before opening the SFTP transaction.
// A partial transfer has no effect on activation or installed bytes.
func (r remote) upload(tx string, files map[string][]byte, bootstrap bool) error {
	if !rules.ValidDeploymentID(tx) {
		return errors.New("invalid transaction ID")
	}
	tmp, err := os.MkdirTemp("", "rule-upload-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	base := "/" + r.Root + "/" + metadata + "staging/" + tx
	var batch strings.Builder
	if bootstrap {
		fmt.Fprintf(&batch, "-mkdir %q\n-mkdir %q\n", path.Dir(path.Dir(base)), path.Dir(base))
	}
	fmt.Fprintf(&batch, "mkdir %q\n", base)
	dirs := map[string]bool{".": true}
	if !bootstrap {
		dirs["delta"] = true
		fmt.Fprintf(&batch, "mkdir %q\n", base+"/delta")
	}
	names := make([]string, 0, len(files))
	for name := range files {
		if err := ruleinventory.ValidatePath(name); err != nil {
			return err
		}
		if strings.ContainsAny(name, "[]") {
			return errors.New("unsupported SFTP glob in member name")
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for i, name := range names {
		parent := ""
		for _, part := range strings.Split(path.Dir(name), "/") {
			parent = path.Join(parent, part)
			if !dirs[parent] {
				fmt.Fprintf(&batch, "mkdir %q\n", base+"/"+parent)
				dirs[parent] = true
			}
		}
		local := filepath.Join(tmp, fmt.Sprint(i))
		if err = os.WriteFile(local, files[name], 0600); err != nil {
			return err
		}
		fmt.Fprintf(&batch, "put %q %q\n", local, base+"/"+name)
	}
	return transfer(batch.String())
}

func (r remote) invoke(op, id, tx, digest string, out any) (string, error) {
	exe := r.Root + "/bin/" + installer
	if op == "prepare-migration" || op == "setup-observation" {
		exe = r.Root + "/" + metadata + "staging/" + tx + "/" + installer
	}
	args := []string{"-c", `set -eu; source .agents/skills/use-windows-pc/scripts/resolve-pc.sh
exec python3 .agents/skills/use-windows-pc/scripts/windowsagent_client.py --url "$WINDOWS_AGENT_HTTP_ORIGIN" --timeout 200 exec run "$@"`, "windows-rule",
		"--executable", strings.ReplaceAll(exe, "/", `\`), "--execution-timeout", "180", "--max-output-bytes", "65536", "--arg=--operation=" + op}
	for k, v := range map[string]string{"rule": id, "transaction": tx, "sha256": digest} {
		if v != "" {
			args = append(args, "--arg=--"+k+"="+v)
		}
	}
	data, err := command(nil, "bash", args...)
	if err != nil {
		return "", err
	}
	t, err := completion(data)
	if err != nil {
		return t.InvocationID, err
	}
	return t.InvocationID, json.Unmarshal([]byte(t.Output.Stdout.Text), out)
}
