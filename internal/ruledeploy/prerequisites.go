package ruledeploy

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rulepackage"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

var ErrPrerequisite = errors.New("separate runtime maintenance required")

type artifact struct {
	ArtifactID string `json:"artifactId"`
	Filename   string `json:"filename"`
	SHA256     string `json:"sha256"`
}

func (a artifact) check(root string) error {
	if !ruleinventory.ValidHash(a.SHA256) || ruleinventory.ValidatePath(a.Filename) != nil || strings.Contains(a.Filename, "/") {
		return errors.New("invalid artifact pin")
	}
	b, err := ruleinventory.Read(root, a.Filename, 512<<20)
	if err != nil {
		return err
	}
	if ruleinventory.Hash(b) != a.SHA256 {
		return fmt.Errorf("digest mismatch for %s", a.Filename)
	}
	return nil
}

func readConfig(dir, name string, out any) error {
	b, err := ruleinventory.Read(dir, name, 1<<20)
	if err != nil {
		return err
	}
	if err = strictjson.Validate(b); err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func checkOCR(root string, profile rules.RuntimeProfileDeclaration) error {
	if _, err := ruleinventory.Read(root, "PpOcr.DirectML.exe", 256<<20); err != nil {
		return err
	}
	var c struct {
		Model, Characters, DetectionModel, RecognitionModel artifact
		Runtime                                             string
		Inference                                           struct{ Device string }
	}
	name := "runtime-config.json"
	switch profile.Runtime {
	case rules.PpOcrWorkerRuntimeV1:
		if profile.ArtifactID != "ppocrv6-small-rec-onnx-official-w480" {
			if ruleinventory.ValidatePath(profile.ArtifactID) != nil || strings.Contains(profile.ArtifactID, "/") {
				return errors.New("invalid OCR artifact ID")
			}
			root = filepath.Join(root, "recognition", profile.ArtifactID)
		}
	case rules.PpOcrTextRegionsWorkerRuntimeV1:
		name = "text-regions-runtime-config.json"
	default:
		return errors.New("unsupported resident runtime")
	}
	if err := readConfig(root, name, &c); err != nil {
		return err
	}
	if c.Inference.Device != "directml:0" {
		return errors.New("OCR provider differs from directml:0")
	}
	if err := c.Characters.check(root); err != nil {
		return err
	}
	if profile.Runtime == rules.PpOcrWorkerRuntimeV1 {
		if c.Runtime != "ppocr-onnx-dml-v1" || c.Model.ArtifactID != profile.ArtifactID {
			return errors.New("OCR recognition identity mismatch")
		}
		return c.Model.check(root)
	}
	if c.Runtime != "ppocr-onnx-dml-text-regions-v1" || c.DetectionModel.ArtifactID != profile.ArtifactID {
		return errors.New("OCR detection identity mismatch")
	}
	if err := c.DetectionModel.check(root); err != nil {
		return err
	}
	return c.RecognitionModel.check(root)
}

func checkScreenParser(root string, model artifact) error {
	if ruleinventory.ValidatePath(model.ArtifactID) != nil || strings.Contains(model.ArtifactID, "/") {
		return errors.New("invalid ScreenParser model ID")
	}
	if err := model.check(filepath.Join(root, "models", model.ArtifactID)); err != nil {
		return err
	}
	dir := filepath.Join(root, "runtimes", rulepackage.ScreenParser)
	versions, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	verified := 0
	for _, v := range versions {
		if !v.IsDir() || !ruleinventory.ValidHash(v.Name()) {
			continue
		}
		path := filepath.Join(dir, v.Name())
		var bundle struct {
			SchemaVersion int    `json:"schemaVersion"`
			Architecture  string `json:"architecture"`
			SelfContained bool   `json:"selfContained"`
			Framework     string `json:"targetFramework"`
			DirectML      string `json:"onnxRuntimeDirectML"`
			Bytes         int64  `json:"bytes"`
			RuntimeID     string `json:"runtimeId"`
			Filename      string `json:"filename"`
			SHA256        string `json:"sha256"`
			Subsystem     string `json:"subsystem"`
		}
		if err = readConfig(path, "runtime-artifact.json", &bundle); err != nil {
			return err
		}
		// Retired GUI loop builds can coexist in the artifact cache. Only the
		// supported console runtime can satisfy this on-demand prerequisite.
		if bundle.Subsystem == "windows" {
			continue
		}
		if bundle.SchemaVersion != 1 || bundle.Architecture != "win-x64" || !bundle.SelfContained || bundle.Framework != "net8.0-windows" || bundle.DirectML != "1.24.4" ||
			bundle.RuntimeID != rulepackage.ScreenParser || bundle.SHA256 != v.Name() || bundle.Subsystem != "console" || bundle.Filename != "ScreenParser.DirectML.exe" {
			return errors.New("ScreenParser runtime identity mismatch")
		}
		if err = (artifact{Filename: bundle.Filename, SHA256: bundle.SHA256}).check(path); err != nil {
			return err
		}
		stat, err := os.Stat(filepath.Join(path, bundle.Filename))
		if err != nil || stat.Size() != bundle.Bytes {
			return errors.New("ScreenParser runtime size mismatch")
		}
		verified++
	}
	if verified == 0 {
		return errors.New("no verified ScreenParser runtime")
	}
	return nil
}

// CheckPrerequisites verifies external artifact bytes at the installer-owned
// paths. It never downloads, starts, or silently substitutes a model.
func (e *Engine) CheckPrerequisites(dir string, m rulepackage.Manifest) error {
	data := filepath.Dir(e.root)
	b, err := ruleinventory.Read(dir, rules.RuleFilename, 64<<10)
	if err != nil {
		return err
	}
	descriptor, err := rules.ParseDescriptor(b)
	if err != nil {
		return err
	}
	for id, profile := range descriptor.RuntimeProfiles {
		if err := checkOCR(filepath.Join(data, "runtimes", "ppocr-w480"), profile); err != nil {
			return fmt.Errorf("%w: profile %s: %w", ErrPrerequisite, id, err)
		}
	}
	for id, a := range descriptor.Actions {
		if a.Runtime == rulepackage.ScreenParser {
			var manifest struct{ Model artifact }
			if err = readConfig(dir, a.Path+"/manifest.json", &manifest); err != nil {
				return err
			}
			if err = checkScreenParser(filepath.Join(data, "screenparser"), manifest.Model); err != nil {
				return fmt.Errorf("%w: %s: %w", ErrPrerequisite, id, err)
			}
		}
	}
	return nil
}
