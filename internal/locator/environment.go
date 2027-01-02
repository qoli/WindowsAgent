package locator

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/qoli/WindowsAgent/internal/episodelive"
)

// EnvironmentDir is shared by the installer and the lazy worker launcher.
func EnvironmentDir(tool string) (string, error) {
	name := map[string]string{Text: "ocr", Object: "sam", containerWorker: "dino"}[tool]
	if name == "" {
		return "", ErrRequest
	}
	root, err := episodelive.StateRoot()
	if err != nil {
		return "", err
	}
	dir := root
	for _, part := range []string{"Tools", "realtime-action", "cache", "locators", name, "bin"} {
		dir = filepath.Join(dir, part)
		if info, err := os.Lstat(dir); err == nil {
			if !info.IsDir() {
				return "", fmt.Errorf("invalid locator directory %s", dir)
			}
		} else if !os.IsNotExist(err) {
			return "", err
		}
	}
	return filepath.Dir(dir), nil
}

func workerCommand(tool, python, model string) (*exec.Cmd, error) {
	args := []string{"-B", "-u", "-m", "tools.realtime_action.locator", tool, model}
	if python != "" {
		return exec.Command(python, args...), nil
	}
	dir, err := EnvironmentDir(tool)
	if err != nil {
		return nil, err
	}
	python = filepath.Join(dir, "bin", "python")
	if _, err := exec.LookPath(python); err != nil {
		return nil, fmt.Errorf("LOCATE_WORKER_START: %s: %w (run go run ./tools/realtime_action/locators)", tool, err)
	}
	// Ignore ambient PYTHONPATH, PYTHONHOME and user site packages.
	cmd := exec.Command(python, append([]string{"-E", "-s"}, args...)...)
	if tool != Text && model == "" && os.Getenv("HF_HOME") == "" {
		home, err := os.ReadFile(filepath.Join(dir, "hf-home"))
		if err == nil {
			cmd.Env = append(os.Environ(), "HF_HOME="+string(home))
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	return cmd, nil
}
