package qwen4

import (
	"bytes"
	"context"
	"github.com/qoli/WindowsAgent/internal/videocapture"
	"image"
	"testing"
)

func TestRegionSeparateFeatures(t *testing.T) {
	s, m, e, _ := testStream(t)
	s.reuseIdentical = true
	m.publish(2, 1)
	p := m.last
	p.Width, p.Height, p.PixelFormat = 3, 3, videocapture.PixelFormatBGRX32BottomUp
	p.Pixels = make([]byte, 36)
	for i := range p.Pixels {
		p.Pixels[i] = byte(i)
	}
	ctx := context.Background()
	if _, err := s.Begin(ctx, 1); err != nil {
		t.Fatal(err)
	}
	a, err := s.Ask(ctx, "full", 32)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.AskRegion(ctx, image.Rect(-1, 0, 2, 2), "invalid", 32); err != ErrRequest {
		t.Fatal(err)
	}
	b, err := s.AskRegion(ctx, image.Rect(1, 0, 3, 2), "crop", 32)
	if err != nil || b.Frame.Handle == a.Frame.Handle || b.Frame.Digest == a.Frame.Digest || b.Frame.Evidence.SHA256 != p.SHA256 || s.previous != nil {
		t.Fatal(err, b)
	}
	expected := append(bytes.Clone(p.Pixels[16:24]), p.Pixels[28:]...)
	if !bytes.Equal(e.calls[1].image.pixels, expected) {
		t.Fatal("inverted crop")
	}
	c, err := s.Ask(ctx, "full again", 32)
	if err != nil || c.Frame.Handle == a.Frame.Handle || c.ReusedImage != 0 || e.encodes != 3 || !bytes.Equal(e.calls[2].image.pixels, p.Pixels) {
		t.Fatal(err, c)
	}
	close(m.invalid)
	if _, err = s.AskRegion(ctx, image.Rect(0, 0, 1, 1), "revoked", 32); err != ErrChanged {
		t.Fatal(err)
	}
}
