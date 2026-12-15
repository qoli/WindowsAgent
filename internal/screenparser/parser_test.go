package screenparser

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"github.com/qoli/WindowsAgent/internal/artifact"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func TestCaptureIntegrity(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 1, 1))
	im.Set(0, 0, color.RGBA{1, 2, 3, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	m := &artifact.Metadata{Width: 1, Height: 1, SHA256: fmt.Sprintf("%x", sha256.Sum256(b.Bytes()))}
	m.Foreground.ExecutableName = "Example.exe"
	rgb, err := pixels(m, b.Bytes())
	if err != nil || !bytes.Equal(rgb, []byte{1, 2, 3}) {
		t.Fatal(rgb, err)
	}
	m.Width = 2
	if _, err = pixels(m, b.Bytes()); err == nil {
		t.Fatal("accepted wrong dimensions")
	}
	m.Width = 1
	m.SHA256 = "other"
	if _, err = pixels(m, b.Bytes()); err == nil {
		t.Fatal("accepted wrong digest")
	}
}

func TestResponseBinding(t *testing.T) {
	m := &artifact.Metadata{ID: "capture", Width: 10, Height: 20}
	m.Foreground.ExecutableName = "Example.exe"
	good := `{"schemaVersion":1,"status":"ok","requestId":"req","targetExecutable":"Example.exe","runtime":"pinned","provider":"DirectML","adapterIndex":0,"model":{"sha256":"hash","precision":"fp16"},"frame":{"artifactId":"capture","rgbSha256":"rgb","width":10,"height":20},"detectionCount":0,"detections":[]}`
	check := func(s string) error { return validate([]byte(s), "req", m, "rgb", "pinned", "hash") }
	if err := check(good); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"Example.exe", "capture", "DirectML", "fp16", "hash", "pinned", `"req"`, `"rgb"`} {
		if check(strings.Replace(good, bad, "other", 1)) == nil {
			t.Errorf("accepted mismatched %s", bad)
		}
	}
}
