// Package regionbatch plans and verifies atomic reads of multiple native
// screen rectangles. It has no capture backend or application coordinates.
package regionbatch

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/qoli/WindowsAgent/internal/capture"
)

const (
	MaxRegions = 16
	MaxPixels  = 65_536
	// D3D11_TEXTURE2D_U_OR_V_DIMENSION, feature level 11.
	maxSide = 16_384
)

// Validate rejects ambiguous requests before starting a capture session.
func Validate(req capture.RegionRequest) error {
	if req.Region != (capture.ReferenceRegion{}) || req.Sampling != capture.SamplingNative {
		return errors.New("a region batch requires native sampling and no single region")
	}
	if len(req.Regions) == 0 || len(req.Regions) > MaxRegions {
		return fmt.Errorf("a region batch requires 1 through %d regions", MaxRegions)
	}
	if req.MaxPixels == 0 || req.MaxPixels > MaxPixels || uint64(len(req.Regions)) > req.MaxPixels {
		return errors.New("invalid region batch pixel budget")
	}
	for i, region := range req.Regions {
		if err := region.Validate(); err != nil {
			return fmt.Errorf("region %d: %w", i, err)
		}
	}
	return nil
}

type Plan struct {
	Viewport capture.PixelRegion
	Regions  []capture.PixelRegion
	Pixels   int
}

// Map accounts for every returned pixel, including overlaps, before GPU work.
func Map(req capture.RegionRequest, width, height int) (Plan, error) {
	if err := Validate(req); err != nil {
		return Plan{}, err
	}
	if width <= 0 || width > maxSide || height <= 0 || height > maxSide {
		return Plan{}, capture.Failure("screen_region_invalid", "invalid batch frame dimensions", nil)
	}
	plan := Plan{Regions: make([]capture.PixelRegion, len(req.Regions))}
	for i, r := range req.Regions {
		vp, p, err := capture.MapReferenceRegion(width, height, r)
		if err != nil {
			return Plan{}, capture.Failure("screen_region_invalid", "failed to map batch region", err)
		}
		plan.Viewport, plan.Regions[i] = vp, p
		plan.Pixels += p.Width * p.Height
		if uint64(plan.Pixels) > req.MaxPixels {
			return Plan{}, capture.Failure("screen_pixel_limit_exceeded", fmt.Sprintf("mapped regions exceed the %d pixel limit at region %d", req.MaxPixels, i), nil)
		}
	}
	return plan, nil
}

// Read stacks adjacent equal-width rectangles in request order. Each call to
// read must use the same source frame. No gaps or unrequested pixels are read.
func (p Plan) Read(ctx context.Context, read func([]capture.PixelRegion, int, int) ([]uint32, error)) ([]uint32, error) {
	out := make([]uint32, 0, p.Pixels)
	for rects := p.Regions; len(rects) > 0; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		w, h, n := rects[0].Width, rects[0].Height, 1
		for n < len(rects) && rects[n].Width == w && h+rects[n].Height <= maxSide {
			h += rects[n].Height
			n++
		}
		pixels, err := read(rects[:n:n], w, h)
		if err != nil {
			return nil, err
		}
		if len(pixels) != w*h {
			return nil, capture.Failure("screen_region_invalid", "region group returned an invalid pixel count", nil)
		}
		out = append(out, pixels...)
		rects = rects[n:]
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// Verify recomputes the ordered mapping at the receiving boundary. Accepting a
// syntactically valid but reordered batch could attribute pixels to the wrong UI.
func Verify(req capture.RegionRequest, result capture.RegionResult) error {
	want, err := Map(req, result.FrameWidth, result.FrameHeight)
	if err != nil {
		return err
	}
	if result.PhysicalRegion != (capture.PixelRegion{}) || result.ImageWidth != 0 || result.ImageHeight != 0 ||
		result.Viewport != want.Viewport || !slices.Equal(result.PhysicalRegions, want.Regions) || len(result.Pixels) != want.Pixels {
		return errors.New("captured batch does not match the authorized regions")
	}
	return nil
}
