package ocrworker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/imagefx"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
)

// PreviewFX invokes the same kernels as the worker on one local RGB24 image.
// The caller selects a trusted executable or framework-dependent DLL. This
// entry point is for offline developer tools only, never an Action or RPC.
func PreviewFX(ctx context.Context, worker string, plan *imagefx.Plan, width, height int, rgb []byte) ([]byte, *Preprocessing, error) {
	if !filepath.IsAbs(worker) || plan == nil || (len(plan.Detection) == 0) == (len(plan.Recognition) == 0) {
		return nil, nil, errors.New("FX preview requires an absolute worker path and exactly one stage")
	}
	if width < 1 || width > 4096 || height < 1 || height > 2048 || width*height > 262144 || len(rgb) != width*height*3 {
		return nil, nil, errors.New("invalid preview RGB24 dimensions")
	}
	inputHash := ruleinventory.Hash(rgb)
	params := map[string]any{
		"requestId": "preview", "artifactId": "local-image", "capturedAt": time.Now().UTC().Format("2006-01-02T15:04:05.000000Z07:00"),
		"width": width, "height": height, "rgbBase64": rgb, "sha256": inputHash,
	}
	_, hash, err := prepareFX(params, "preview", plan)
	if err != nil {
		return nil, nil, err
	}
	body, err := json.Marshal(params)
	if err != nil {
		return nil, nil, err
	}
	var stdin bytes.Buffer
	if err := writeFrameLimit(&stdin, body, MaxTextRegionsFrameBytes); err != nil {
		return nil, nil, err
	}
	var cmd *exec.Cmd
	if strings.EqualFold(filepath.Ext(worker), ".dll") {
		cmd = exec.CommandContext(ctx, "dotnet", worker, "--fx-preview")
	} else {
		cmd = exec.CommandContext(ctx, worker, "--fx-preview")
	}
	configureWorkerCommand(cmd)
	stdout, stderr := &limitedBuffer{limit: MaxTextRegionsFrameBytes + 4}, &limitedBuffer{limit: 64 << 10}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = &stdin, stdout, stderr
	if err := cmd.Run(); err != nil {
		return nil, nil, fmt.Errorf("FX preview failed: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	frame, err := readFrameLimit(&stdout.data, MaxTextRegionsFrameBytes)
	if err != nil {
		return nil, nil, err
	}
	var result struct {
		InputSHA256   string         `json:"inputSha256"`
		RGB           []byte         `json:"rgbBase64"`
		Preprocessing *Preprocessing `json:"preprocessing"`
	}
	if err := decodeStrict(frame, &result); err != nil {
		return nil, nil, err
	}
	if err := result.Preprocessing.check(plan, hash, 1); err != nil {
		return nil, nil, err
	}
	passes := result.Preprocessing.Detection
	if len(passes) == 0 {
		passes = result.Preprocessing.Recognition
	}
	if stdout.data.Len() != 0 || result.InputSHA256 != inputHash || len(result.RGB) != len(rgb) || passes[len(passes)-1].OutputSHA256 != ruleinventory.Hash(result.RGB) {
		return nil, nil, errors.New("FX preview output does not match the request and pass evidence")
	}
	return result.RGB, result.Preprocessing, nil
}
