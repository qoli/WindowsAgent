package actionlaunch

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

// Check only the Rule binding and declared model/provider pins. The external
// DirectML process owns its full manifest, artifact and frame validation.
func inspectScreenParser(a rules.Action) (Inspection, error) {
	const limit = 1 << 20
	name := filepath.Join(a.Root, "manifest.json")
	stat, err := os.Lstat(name)
	if err != nil {
		return Inspection{}, err
	}
	if !stat.Mode().IsRegular() || stat.Size() > limit {
		return Inspection{}, errors.New("ScreenParser manifest must be a regular file at most 1 MiB")
	}
	f, err := os.Open(name)
	if err != nil {
		return Inspection{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return Inspection{}, err
	}
	if len(data) > limit {
		return Inspection{}, errors.New("ScreenParser manifest exceeds 1 MiB")
	}
	if err := strictjson.Validate(data); err != nil {
		return Inspection{}, err
	}
	var m struct {
		SchemaVersion int    `json:"schemaVersion"`
		ModuleID      string `json:"moduleId"`
		Kind          string `json:"kind"`
		Runtime       string `json:"runtime"`
		Target        string `json:"targetExecutable"`
		Model         struct {
			ArtifactID string `json:"artifactId"`
			SHA256     string `json:"sha256"`
			Precision  string `json:"precision"`
		} `json:"model"`
		Inference struct {
			Device string `json:"device"`
		} `json:"inference"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return Inspection{}, err
	}
	if m.SchemaVersion != 1 || m.Kind != "action" || m.ModuleID != a.ID || m.Target != a.RuleID || m.Runtime != a.Runtime {
		return Inspection{}, errors.New("ScreenParser manifest must bind the declared Action, Rule and runtime")
	}
	digest, err := hex.DecodeString(m.Model.SHA256)
	if err != nil || len(digest) != sha256.Size || m.Model.SHA256 != strings.ToLower(m.Model.SHA256) || strings.TrimSpace(m.Model.ArtifactID) == "" || m.Model.Precision != "fp16" || m.Inference.Device != "directml:0" {
		return Inspection{}, errors.New("ScreenParser requires a SHA-256 pinned FP16 model and directml:0")
	}
	return Inspection{}, nil
}
