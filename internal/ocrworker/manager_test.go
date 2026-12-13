package ocrworker

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/rules"
)

func TestProfileReplacementInvalidatesFailedGeneration(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Game.exe")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# Test"), 0600); err != nil {
		t.Fatal(err)
	}
	publish := func(artifact string) {
		data := `{"schemaVersion":6,"description":"Profile","runtimeProfiles":{"ocr":{"runtime":"ppocr-onnx-dml-worker-v1","residency":"while-rule-active","artifactId":"` + artifact + `"}},"actions":{},"ephemeralActionSequence":{"allowedActions":[]},"registrations":{}}`
		if err := os.WriteFile(filepath.Join(dir, "rule.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := rules.New(root)
	if err != nil {
		t.Fatal(err)
	}
	runtime := t.TempDir()
	if err := os.WriteFile(filepath.Join(runtime, "PpOcr.DirectML.exe"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(store, runtime, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	var admitted *rules.Snapshot
	for _, v := range []string{"model-a", "model-b"} {
		publish(v)
		if admitted == nil {
			admitted, err = store.Pin(context.Background(), "Game.exe")
			if err != nil {
				t.Fatal(err)
			}
			defer admitted.Close()
		}
		if err := m.Reconcile(context.Background(), "Game.exe"); err != nil {
			t.Fatal(err)
		}
		if e := m.failed["ocr"]; e == nil || !strings.Contains(e.Error(), v) {
			t.Fatalf("expected lookup of %s, got %v", v, e)
		}
	}
	for _, test := range []struct {
		snapshot *rules.Snapshot
		want     string
	}{{admitted, "model-a"}, {nil, "model-b"}} {
		_, err := m.Recognize(context.Background(), "Game.exe", "ocr", Request{Snapshot: test.snapshot})
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("expected %s, got %v", test.want, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "rule.json"), []byte(`{"schemaVersion":6,"description":"Profile","runtimeProfiles":{},"actions":{},"ephemeralActionSequence":{"allowedActions":[]},"registrations":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Reconcile(context.Background(), "Game.exe"); err != nil {
		t.Fatal(err)
	}
	if len(m.profiles) != 0 || len(m.failed) != 0 {
		t.Fatal("stale profile state after revocation")
	}
	if _, err := m.Recognize(context.Background(), "Game.exe", "ocr", Request{Snapshot: admitted}); err == nil || strings.Contains(err.Error(), "model-a") {
		t.Fatalf("reused revoked profile: %v", err)
	}
}
