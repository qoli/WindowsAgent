package main

import (
	"encoding/json"
	"flag"
	"github.com/qoli/WindowsAgent/internal/qwen4"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func parseProfile(t *testing.T, doc string, args ...string) (*qwen4.Plan, error) {
	t.Helper()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	var c inferenceConfig
	c.flags(fs)

	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	var path string
	if doc != "" {
		path = filepath.Join(t.TempDir(), "profile.json")
		if err := os.WriteFile(path, []byte(doc), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return resolveInference(fs, path, c)
}

func TestCustomVisionSelection(t *testing.T) {
	const base = `{"api":"qwen4","model":"/missing"`
	for _, tc := range []struct {
		doc    string
		args   []string
		custom bool
	}{
		{base + "}", nil, false},
		{base + `,"customVision":false}`, []string{"--custom-vision"}, true},
		{base + `,"customVision":true}`, nil, true},
		{base + `,"customVision":true}`, []string{"--custom-vision=false"}, false},
	} {
		_, err := parseProfile(t, tc.doc, tc.args...)
		want := "invalid config.json metadata"
		if tc.custom {
			want = "customVision requires"
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
	for _, doc := range []string{base + `,"customVision":null}`, base + `,"customVision":"true"}`, `{"api":"openai-responses","model":"gpt-5.4","customVision":false}`} {
		if _, err := parseProfile(t, doc); err == nil {
			t.Fatal(doc)
		}
	}
}

// CPU-only preflight against a real local profile, without starting either worker.
func TestVisionProfilePreflight(t *testing.T) {
	model, profile, vision := os.Getenv("QWEN4_TEST_MODEL"), os.Getenv("QWEN4_TEST_PROFILE"), os.Getenv("QWEN4_TEST_VISION")
	if os.Getenv("QWEN4_STRATA_VISION_ACCEPTANCE") != "1" || model == "" || profile == "" || vision == "" {
		t.Skip("requires local profiles for both vision providers")
	}
	cfg := map[string]any{"api": "qwen4", "model": model, "strataProfile": profile, "vision": "/missing"}
	check := func(want string, args ...string) {
		t.Helper()
		doc, _ := json.Marshal(cfg)
		p, err := parseProfile(t, string(doc), args...)
		if err != nil {
			t.Fatal(err)
		}
		if got := p.Identity().Vision; !strings.HasPrefix(got, want) {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
	check("Strata")
	check("MLX", "--custom-vision", "--vision", vision)
	cfg["customVision"] = true
	cfg["vision"] = vision
	check("MLX")
	check("Strata", "--custom-vision=false")
}
