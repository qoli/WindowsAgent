package regionbatch

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/qoli/WindowsAgent/internal/capture"
)

func fixture() capture.RegionRequest {
	return capture.RegionRequest{
		Sampling: capture.SamplingNative, MaxPixels: 26,
		Regions: []capture.ReferenceRegion{
			{X: 12, Y: 60, Width: 3, Height: 2},
			{X: 25, Y: 3, Width: 3, Height: 5},
			{X: 4, Y: 7, Width: 5, Height: 1},
		},
	}
}

func TestPlanNativeOrderAndGroups(t *testing.T) {
	r := fixture()
	p, err := Map(r, 1920, 1080)
	if err != nil {
		t.Fatal(err)
	}
	var calls []capture.PixelRegion
	got, err := p.Read(context.Background(), func(parts []capture.PixelRegion, w, h int) ([]uint32, error) {
		calls = append(calls, capture.PixelRegion{Width: w, Height: h})
		var out []uint32
		for _, part := range parts {
			for j := 0; j < part.Width*part.Height; j++ {
				out = append(out, uint32(part.Top))
			}
		}
		return out, nil
	})
	if err != nil || !slices.Equal(calls, []capture.PixelRegion{{Width: 3, Height: 7}, {Width: 5, Height: 1}}) ||
		len(got) != 26 || got[0] != 60 || got[5] != 60 || got[6] != 3 || got[20] != 3 || got[21] != 7 || got[25] != 7 {
		t.Fatalf("calls=%v pixels=%v err=%v", calls, got, err)
	}
	result := capture.RegionResult{FrameWidth: 1920, FrameHeight: 1080, Viewport: p.Viewport, PhysicalRegions: p.Regions, Pixels: got}
	if err := Verify(r, result); err != nil {
		t.Fatal(err)
	}
	result.PhysicalRegions[0], result.PhysicalRegions[1] = result.PhysicalRegions[1], result.PhysicalRegions[0]
	if Verify(r, result) == nil {
		t.Fatal("accepted wrong order")
	}
}

func TestPlanRejectsAmbiguousOrInvalidInputs(t *testing.T) {
	for name, modify := range map[string]func(*capture.RegionRequest){
		"single plus batch":    func(r *capture.RegionRequest) { r.Region = r.Regions[0] },
		"excess area":          func(r *capture.RegionRequest) { r.MaxPixels = 25 },
		"empty":                func(r *capture.RegionRequest) { r.Regions = nil },
		"too many":             func(r *capture.RegionRequest) { r.Regions = slices.Repeat(r.Regions, 6) },
		"bad tail":             func(r *capture.RegionRequest) { r.Regions[2].Y = 1080 },
		"overflow":             func(r *capture.RegionRequest) { r.Regions[1].Width = math.MaxInt },
		"wrong density":        func(r *capture.RegionRequest) { r.Sampling = capture.SamplingReference },
		"overlap still billed": func(r *capture.RegionRequest) { r.Regions[2] = r.Regions[0] },
		"raised limit":         func(r *capture.RegionRequest) { r.MaxPixels = MaxPixels + 1 },
	} {
		r := fixture()
		modify(&r)
		if _, err := Map(r, 1920, 1080); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	r := fixture()
	_, err := Map(r, 3840, 2160)
	var ce *capture.Error
	if !errors.As(err, &ce) || ce.Code != "screen_pixel_limit_exceeded" {
		t.Fatalf("density: %v", err)
	}
	r.MaxPixels *= 4
	p, err := Map(r, 5120, 2160)
	if err != nil || p.Pixels != 104 || p.Viewport.Left != 640 || p.Regions[0].Left != 664 {
		t.Fatalf("viewport=%+v %v", p, err)
	}
}

func TestPlanReadIsAtomic(t *testing.T) {
	p, err := Map(fixture(), 1920, 1080)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cancel", "short", "failure"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			marker := errors.New("readback failure")
			calls := 0
			pixels, err := p.Read(ctx, func(_ []capture.PixelRegion, w, h int) ([]uint32, error) {
				calls++
				if calls == 1 {
					if name == "cancel" {
						cancel()
					}
					return make([]uint32, w*h), nil
				}
				if name == "short" {
					return nil, nil
				}
				return nil, marker
			})
			if pixels != nil || err == nil || (name == "cancel" && (!errors.Is(err, context.Canceled) || calls != 1)) || (name == "failure" && !errors.Is(err, marker)) {
				t.Fatalf("pixels=%v err=%v calls=%d", pixels, err, calls)
			}
		})
	}
}

func TestPlanSeparatesTallGroups(t *testing.T) {
	r := fixture()
	r.Regions = slices.Repeat([]capture.ReferenceRegion{{Width: 1, Height: 1080}}, 16)
	r.MaxPixels = 17_280
	p, err := Map(r, 1920, 1080)
	if err != nil {
		t.Fatal(err)
	}
	var heights []int
	_, err = p.Read(context.Background(), func(_ []capture.PixelRegion, w, h int) ([]uint32, error) {
		heights = append(heights, h)
		return make([]uint32, w*h), nil
	})
	if err != nil || !slices.Equal(heights, []int{16200, 1080}) {
		t.Fatalf("heights=%v err=%v", heights, err)
	}
}
