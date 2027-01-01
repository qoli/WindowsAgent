package qwen4

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestStrataPixels(t *testing.T) {
	raw := []byte{3, 2, 1, 0, 6, 5, 4, 0}
	if got := strataPixels(1, 2, raw, Identity{Width: 1, Height: 2}); !bytes.Equal(got, []byte("P6\n1 2\n255\n\x04\x05\x06\x01\x02\x03")) {
		t.Fatal(got)
	}
}

func TestStrataVisionProfile(t *testing.T) {
	exe, _ := os.Executable()
	v := strataVisionProfile{Exe: exe, Model: exe, MMProj: exe, GPU: true, Max: 1024}
	if _, err := v.command(510); err != nil {
		t.Fatal(err)
	}
	if _, err := v.command(1296); err == nil {
		t.Fatal("ignored profile limit")
	}
	v.GPU = false
	if _, err := v.command(510); err == nil {
		t.Fatal("accepted CPU")
	}
}

func TestStrataVisionAcceptance(t *testing.T) {
	if os.Getenv("QWEN4_STRATA_VISION_ACCEPTANCE") != "1" {
		t.Skip("requires local GPU and private Qwen4 profile")
	}
	c := Config{ModelDir: os.Getenv("QWEN4_TEST_MODEL"), StrataProfile: os.Getenv("QWEN4_TEST_PROFILE"), Width: 960, Height: 544, StrataVision: true}
	t.Run("Strata", func(t *testing.T) { checkVisionColors(t, c) })
	if exe := os.Getenv("QWEN4_TEST_VISION"); exe != "" {
		c.StrataVision = false
		c.VisionExecutable = exe
		t.Run("MLX", func(t *testing.T) { checkVisionColors(t, c) })
	}
}

func checkVisionColors(t *testing.T, c Config) {
	p, err := Inspect(c)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	n, err := p.Start(ctx, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	for i, color := range []string{"red", "blue"} {
		b := make([]byte, 64*32*4)
		for j := 2 - i*2; j < len(b); j += 4 {
			b[j] = 255
		}
		a, err := n.ask(ctx, branch{key: uint64(i + 1), prompt: "What color is this image? Reply in one English word.", limit: 32, image: &visionInput{width: 64, height: 32, pixels: b}})
		if err != nil || !strings.Contains(strings.ToLower(a.Text), color) {
			t.Fatalf("expected %s, got %q: %v", color, a.Text, err)
		}
		t.Log(p.Identity().Vision, a.Text)
	}
}
