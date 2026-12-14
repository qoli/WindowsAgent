package ruleworkspace

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"

	"github.com/qoli/WindowsAgent/internal/rulepackage"
)

// Provenance scopes the dirty flag to this executable, including new files.
// The diff is advisory. The frozen inventory is the deployment authority.
func Provenance(dir string) (rulepackage.Source, []string, error) {
	var s rulepackage.Source
	git := func(args ...string) ([]byte, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		data, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("workspace Git %s: %w", args[0], err)
		}
		return data, nil
	}
	head, err := git("rev-parse", "--verify", "HEAD")
	if err != nil {
		return s, nil, err
	}
	status, err := git("status", "--porcelain=v1", "--no-renames", "-z", "--untracked-files=all", "--", ".")
	if err != nil {
		return s, nil, err
	}
	s.GitRevision = strings.TrimSpace(string(head))
	s.Dirty = len(status) > 0
	paths := []string{}
	for _, line := range bytes.Split(status, []byte{0}) {
		if len(line) > 0 {
			paths = append(paths, string(line))
		}
	}
	return s, paths, nil
}
