package ocrworker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecognitionWorkerSelectsDeclaredBundle(t *testing.T) {
	root := t.TempDir()
	legacy, err := recognitionWorkerPaths(root, legacyRecognitionArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	if legacy["config"] != filepath.Join(root, "runtime-config.json") ||
		legacy["model"] != filepath.Join(root, "ppocrv6-small-rec-w480.onnx") ||
		legacy["characters"] != filepath.Join(root, "ppocrv6-small-characters.json") {
		t.Fatalf("legacy worker paths = %v", legacy)
	}
	const artifactID = "alternate-rec-onnx-w480"
	alternate, err := recognitionWorkerPaths(root, artifactID)
	if err != nil {
		t.Fatal(err)
	}
	modelRoot := filepath.Join(root, "recognition", artifactID)
	if alternate["executable"] != legacy["executable"] ||
		alternate["config"] != filepath.Join(modelRoot, "runtime-config.json") ||
		alternate["model"] != filepath.Join(modelRoot, "model.onnx") ||
		alternate["characters"] != filepath.Join(modelRoot, "characters.json") {
		t.Fatalf("alternate worker paths = %v", alternate)
	}
	for _, path := range legacy {
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	_, err = Start(context.Background(), root, artifactID)
	if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), modelRoot) {
		t.Fatalf("missing declared bundle error = %v", err)
	}
}

func TestRecognitionArtifactIDMustBeACanonicalDirectoryName(t *testing.T) {
	for _, id := range []string{"", "..", "../model", "a/b", `a\b`, "C:alternate", "Uppercase"} {
		if _, err := recognitionWorkerPaths(t.TempDir(), id); err == nil {
			t.Errorf("recognitionWorkerPaths accepted artifact ID %q", id)
		}
	}
}

func TestWorkerFrameRoundTrip(t *testing.T) {
	body := []byte(`{"schemaVersion":2,"id":"ocr-1","ok":true,"result":{"state":"ready"}}`)
	var framed bytes.Buffer
	if err := writeFrame(&framed, body); err != nil {
		t.Fatal(err)
	}
	decoded, err := readFrame(&framed)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decoded, body) {
		t.Fatalf("decoded = %s", decoded)
	}
}

func TestWorkerResponseRejectsUnknownFields(t *testing.T) {
	var response responseEnvelope
	err := decodeStrict([]byte(`{"schemaVersion":2,"id":"ocr-1","ok":true,"result":{},"extra":true}`), &response)
	if err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("error = %v", err)
	}
}

func TestWorkerRequestRGBUsesCanonicalBase64(t *testing.T) {
	request := map[string]any{"rgbBase64": []byte{1, 2, 3}}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != `{"rgbBase64":"AQID"}` {
		t.Fatalf("encoded = %s", encoded)
	}
}
