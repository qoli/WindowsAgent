// Install isolated Apple Silicon locator environments from the checkout.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/qoli/WindowsAgent/internal/locator"
)

const pythonVersion = "3.12.11"

func main() {
	home := flag.String("hf-home", "", "absolute local Hugging Face cache home for SAM and DINO")
	flag.Parse()
	if *home != "" && !filepath.IsAbs(*home) {
		fmt.Fprintln(os.Stderr, "--hf-home requires an absolute path")
		os.Exit(2)
	}
	for _, tool := range []string{locator.Text, locator.Object, "grounding-dino-tiny"} {
		if err := install(tool, *home); err != nil {
			fmt.Fprintln(os.Stderr, tool, err)
			os.Exit(1)
		}
	}
}

func uv(args ...string) error {
	cmd := exec.Command("uv", args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func install(tool, home string) error {
	dir, err := locator.EnvironmentDir(tool)
	if err != nil {
		return err
	}
	lock := filepath.Join("tools", "realtime_action", "locators", filepath.Base(dir)+".lock")
	if _, err := os.Stat(lock); err != nil {
		return err
	}
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
			return err
		}
		if err := uv("venv", "--python", pythonVersion, dir); err != nil {
			return err
		}
		if err := os.Chmod(dir, 0700); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	python := filepath.Join(dir, "bin", "python")
	// Never sync into an unrelated interpreter or a different Python release.
	version, err := exec.Command(python, "-I", "-c", "import sys,platform; print(platform.python_version(),sys.prefix)").Output()
	if err != nil {
		return err
	}
	if string(version) != pythonVersion+" "+dir+"\n" {
		return fmt.Errorf("unexpected Python environment in %s", dir)
	}
	if err := uv("pip", "sync", "--python", python, "--strict", "--compile-bytecode", lock); err != nil {
		return err
	}
	if err := uv("pip", "check", "--python", python); err != nil {
		return err
	}
	if tool != locator.Text && home != "" {
		return os.WriteFile(filepath.Join(dir, "hf-home"), []byte(home), 0600)
	}
	return nil
}
