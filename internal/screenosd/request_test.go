package screenosd

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDisplayRequest(t *testing.T) {
	now := time.Now()
	show := Request{Version: Version, ID: strings.Repeat("a", 32), Action: "show", At: now.UnixMilli(), Duration: 1, LayoutSHA: strings.Repeat("b", 64)}
	clear := Request{Version: Version, ID: show.ID, Action: "clear", At: show.At}
	if !show.valid(now) || !clear.valid(now) {
		t.Fatal("valid requests")
	}
	show.ReferenceSHA = strings.Repeat("c", 64)
	show.Duration = 3600
	if !show.valid(now) || !show.valid(now.Add(-5*time.Second)) || !show.valid(now.Add(15*time.Second)) {
		t.Fatal("inclusive boundaries")
	}
	for name, change := range map[string]func(*Request){
		"unknown version": func(r *Request) { r.Version++ },
		"path":            func(r *Request) { r.ID = "../" + r.ID[3:] },
		"invalid action":  func(r *Request) { r.Action = "capture" },
		"zero":            func(r *Request) { r.Duration = 0 },
		"too long":        func(r *Request) { r.Duration++ },
		"expired":         func(r *Request) { r.At -= 15001 },
		"future":          func(r *Request) { r.At += 5001 },
		"layout":          func(r *Request) { r.LayoutSHA = strings.Repeat("x", 64) },
		"image":           func(r *Request) { r.ReferenceSHA = "a" },
		"extraneous":      func(r *Request) { r.Action = "clear" },
	} {
		r := show
		change(&r)
		if r.valid(now) {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestConsumeStandaloneScene(t *testing.T) {
	const text = "<overlay><text>保持距離</text></overlay>"
	const mark = `<overlay><arrow x1="100" y1="250" x2="200" y2="200">這裡</arrow></overlay>`
	var buf bytes.Buffer
	bounds := image.Rect(0, 0, 1280, 720)
	if err := jpeg.Encode(&buf, image.NewGray(bounds), nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, xml string
		ref       []byte
		want      string
	}{
		{"message", text, nil, ""},
		{"arrow", mark, buf.Bytes(), ""},
		{"missing", mark, nil, "artifact_unavailable"},
		{"unexpected", text, buf.Bytes(), "unexpected_image"},
		{"malformed", "<overlay>bad</overlay>", nil, "invalid_xml"},
		{"bad image", mark, []byte("no"), "invalid_reference"},
		{"digest", text, nil, "digest_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			r := Request{ID: strings.Repeat("d", 32)}
			write := func(ext string, data []byte) string {
				if err := os.WriteFile(filepath.Join(dir, r.ID+ext), data, 0600); err != nil {
					t.Fatal(err)
				}
				return fmt.Sprintf("%x", sha256.Sum256(data))
			}
			r.LayoutSHA = write(".xml", []byte(tc.xml))
			if tc.name == "digest" {
				r.LayoutSHA = strings.Repeat("0", 64)
			}
			if tc.ref != nil {
				r.ReferenceSHA = write(".jpg", tc.ref)
			}
			scene, im, err := r.scene(dir)
			if tc.want != "" {
				if err == nil || err.Error() != tc.want {
					t.Fatalf("want %q, got %v", tc.want, err)
				}
			} else if err != nil {
				t.Fatal(err)
			} else if tc.ref != nil {
				if im == nil || im.Bounds() != bounds || scene.Summary != "" || len(scene.Tags) != 1 || !scene.Tags[0].Arrow {
					t.Fatal("lost mark or reference")
				}
			} else if im != nil || scene.Summary != "保持距離" {
				t.Fatal("text-only scene")
			}
			if _, e := os.Stat(filepath.Join(dir, r.ID+".xml")); !os.IsNotExist(e) {
				t.Fatal("left consumed scene")
			}
			if im != nil {
				if _, e := os.Stat(filepath.Join(dir, r.ID+".jpg")); !os.IsNotExist(e) {
					t.Fatal("left consumed image")
				}
			}
		})
	}
}
