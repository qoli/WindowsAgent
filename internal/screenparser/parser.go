// Package screenparser runs a pinned, read-only detector on a stored capture.
package screenparser

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/pe"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/qoli/WindowsAgent/internal/artifact"
)

//go:embed profile.json
var profile []byte

// The on-demand console build implements --request/--frame-root/--response.
// Legacy GUI workers share its runtime ID but implement a different protocol.
const runtimeHash = "1b1a4940ef8741287c93ca474f2fb713bdc5147e8e073b6bb6afb5b5f07f27e5"

type config struct {
	SchemaVersion int             `json:"schemaVersion"`
	ModuleID      string          `json:"moduleId"`
	Kind          string          `json:"kind"`
	Runtime       string          `json:"runtime"`
	Target        string          `json:"targetExecutable"`
	Model         json.RawMessage `json:"model"`
	Inference     json.RawMessage `json:"inference"`
}

func verify(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != runtimeHash {
		return errors.New("runtime digest mismatch")
	}
	binary, err := pe.NewFile(f)
	if err != nil {
		return err
	}
	defer binary.Close()
	header, ok := binary.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || binary.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || header.Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_CUI {
		return errors.New("ScreenParser requires the win-x64 on-demand console runtime")
	}
	return nil
}

func pixels(m *artifact.Metadata, data []byte) ([]byte, error) {
	if m.Foreground.ExecutableName == "" || m.Width <= 0 || m.Height <= 0 || m.Width > 16384 || m.Height > 16384 || m.Width*m.Height > 34000000 || fmt.Sprintf("%x", sha256.Sum256(data)) != m.SHA256 {
		return nil, errors.New("invalid capture")
	}
	im, _, err := image.Decode(bytes.NewReader(data))
	if err != nil || im.Bounds().Size() != image.Pt(m.Width, m.Height) {
		return nil, errors.New("invalid capture dimensions")
	}
	rgb := make([]byte, 0, m.Width*m.Height*3)
	for y := 0; y < m.Height; y++ {
		for x := 0; x < m.Width; x++ {
			r, g, b, _ := im.At(x, y).RGBA()
			rgb = append(rgb, byte(r>>8), byte(g>>8), byte(b>>8))
		}
	}
	return rgb, nil
}

func Detect(ctx context.Context, id string, m *artifact.Metadata, data []byte) (json.RawMessage, error) {
	host, err := os.Executable()
	if err != nil {
		return nil, err
	}
	root := filepath.Join(filepath.Dir(filepath.Dir(host)), "screenparser")
	var c config
	if err = json.Unmarshal(profile, &c); err != nil {
		return nil, err
	}
	c.Target = m.Foreground.ExecutableName
	var model struct{ ArtifactID, Filename, SHA256 string }
	if err = json.Unmarshal(c.Model, &model); err != nil {
		return nil, err
	}
	exe := filepath.Join(root, "runtimes", c.Runtime, runtimeHash, "ScreenParser.DirectML.exe")
	if err = verify(exe); err != nil {
		return nil, err
	}
	rgb, err := pixels(m, data)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "screenparser-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := func(name string) string { return filepath.Join(dir, name) }
	digest := fmt.Sprintf("%x", sha256.Sum256(rgb))
	frame := map[string]any{"artifactId": m.ID, "capturedAt": m.CreatedAt.UTC().Format("2006-01-02T15:04:05.000000Z"), "width": m.Width, "height": m.Height, "sha256": digest, "rgbPath": path("frame.rgb")}
	req := map[string]any{"schemaVersion": 1, "requestId": id, "targetExecutable": c.Target, "frame": frame}
	if err = os.WriteFile(path("frame.rgb"), rgb, 0600); err != nil {
		return nil, err
	}
	for name, value := range map[string]any{"config.json": c, "request.json": req} {
		b, e := json.Marshal(value)
		if e != nil {
			return nil, e
		}
		if e = os.WriteFile(path(name), b, 0600); e != nil {
			return nil, e
		}
	}
	cmd := exec.CommandContext(ctx, exe, "--config", path("config.json"), "--model", filepath.Join(root, "models", model.ArtifactID, model.Filename), "--request", path("request.json"), "--frame-root", dir, "--response", path("response.json"))
	configureWorker(cmd)
	cmd.Dir = dir
	var diagnostic bytes.Buffer
	cmd.Stderr = &diagnostic
	if err = cmd.Run(); err != nil {
		return nil, fmt.Errorf("DirectML: %w: %.512s", err, diagnostic.String())
	}
	out, err := os.ReadFile(path("response.json"))
	if err != nil {
		return nil, err
	}
	return out, validate(out, id, m, digest, c.Runtime, model.SHA256)
}

func validate(out []byte, id string, m *artifact.Metadata, digest, runtime, model string) error {
	var v struct {
		SchemaVersion                                          int
		Status, RequestID, TargetExecutable, Provider, Runtime string
		AdapterIndex, DetectionCount                           *int
		Frame                                                  struct {
			ArtifactID, RGBSha256 string
			Width, Height         int
		}
		Model      struct{ SHA256, Precision string }
		Detections []json.RawMessage
	}
	if json.Unmarshal(out, &v) != nil ||
		v.SchemaVersion != 1 ||
		v.Status != "ok" ||
		v.RequestID != id ||
		v.TargetExecutable != m.Foreground.ExecutableName ||
		v.Provider != "DirectML" ||
		v.AdapterIndex == nil ||
		*v.AdapterIndex != 0 ||
		v.Runtime != runtime ||
		v.Model.SHA256 != model ||
		v.Model.Precision != "fp16" ||
		v.Frame.ArtifactID != m.ID ||
		v.Frame.RGBSha256 != digest ||
		v.Frame.Width != m.Width ||
		v.Frame.Height != m.Height ||
		v.Detections == nil ||
		v.DetectionCount == nil ||
		*v.DetectionCount != len(v.Detections) ||
		len(v.Detections) > 700 {
		return errors.New("invalid detector response")
	}
	return nil
}
