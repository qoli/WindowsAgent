package observer

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/observationapi"
	"github.com/qoli/WindowsAgent/internal/regionbatch"
)

type processIdentityResolver func(uint32, string) (ProcessIdentity, error)

type ScreenBackend struct {
	capturer  capture.RegionCapturer
	process   ProcessIdentity
	maxPixels uint64
	resolve   processIdentityResolver
}

func NewScreenBackend(capturer capture.RegionCapturer, process ProcessIdentity, maxPixels uint64) (*ScreenBackend, error) {
	return newScreenBackend(capturer, process, maxPixels, ResolveProcessIdentity)
}

func newScreenBackend(
	capturer capture.RegionCapturer,
	process ProcessIdentity,
	maxPixels uint64,
	resolve processIdentityResolver,
) (*ScreenBackend, error) {
	if capturer == nil {
		return nil, errors.New("screen capturer is required")
	}
	if process.PID == 0 || process.CreationTimeWindows == 0 || !filepath.IsAbs(process.ImagePath) || process.ImageSHA256 == "" {
		return nil, errors.New("exact owning process identity is required")
	}
	if maxPixels == 0 || maxPixels > 65_536 {
		return nil, errors.New("screen maxPixels must be from 1 through 65536")
	}
	if resolve == nil {
		return nil, errors.New("process identity resolver is required")
	}
	return &ScreenBackend{capturer: capturer, process: process, maxPixels: maxPixels, resolve: resolve}, nil
}

func (b *ScreenBackend) Call(ctx context.Context, namespace, operation string, arguments map[string]any) (BackendResult, error) {
	if namespace != observationapi.NamespaceScreen || !observationapi.OperationAllowed(namespace, operation) {
		return BackendResult{}, fmt.Errorf("screen backend does not implement %s.%s", namespace, operation)
	}
	request, err := ParseScreenRequest(operation, arguments, b.maxPixels)
	if err != nil {
		return BackendResult{}, observationapi.NewError(
			"OBSERVER_PROTOCOL_INVALID", "validating-arguments", namespace, operation, err,
		)
	}
	result, err := b.capturer.CaptureRegion(ctx, request)
	if err != nil {
		var observerFailure *observationapi.Error
		if errors.As(err, &observerFailure) {
			return BackendResult{}, observerFailure
		}
		var captureFailure *capture.Error
		if errors.As(err, &captureFailure) && captureFailure.Code == "screen_pixel_limit_exceeded" {
			return BackendResult{}, observationapi.NewError(
				"LIMIT_EXCEEDED", "mapping-screen-region", namespace, operation, err,
			)
		}
		return BackendResult{}, observationapi.NewError(
			"SCREEN_CAPTURE_FAILED", "capturing-primary-monitor", namespace, operation, err,
		)
	}
	observed, err := b.resolve(result.Foreground.ProcessID, result.Foreground.ExecutablePath)
	if err != nil {
		return BackendResult{}, observationapi.NewError(
			"FOREGROUND_CHANGED", "resolving-captured-foreground", namespace, operation, err,
		)
	}
	if !sameProcessIdentity(observed, b.process) {
		return BackendResult{}, observationapi.NewError(
			"FOREGROUND_CHANGED", "validating-captured-foreground", namespace, operation,
			fmt.Errorf("captured foreground PID %d does not match owning PID %d", observed.PID, b.process.PID),
		)
	}
	if err := validateScreenRegionResult(result, request); err != nil {
		return BackendResult{}, observationapi.NewError(
			"SCREEN_CAPTURE_INVALID", "validating-captured-region", namespace, operation, err,
		)
	}
	value := map[string]any{
		"sampling": string(request.Sampling),
		"coordinateSpace": map[string]any{
			"width": capture.ReferenceWidth, "height": capture.ReferenceHeight,
			"fit": "centered-16:9",
		},
		"frame": map[string]any{
			"width": result.FrameWidth, "height": result.FrameHeight,
			"capturedAt": result.Foreground.ObservedAt,
			"foreground": map[string]any{
				"processId":      result.Foreground.ProcessID,
				"executableName": result.Foreground.ExecutableName,
			},
		},
		"viewport": map[string]any{
			"left": result.Viewport.Left, "top": result.Viewport.Top,
			"width": result.Viewport.Width, "height": result.Viewport.Height,
		},
	}
	if request.Regions == nil {
		putImage(value, request.Region, result.PhysicalRegion, result.ImageWidth, result.ImageHeight, result.Pixels)
	} else {
		regions := make([]map[string]any, len(result.PhysicalRegions))
		offset := 0
		for i, box := range result.PhysicalRegions {
			end := offset + box.Width*box.Height
			regions[i] = map[string]any{}
			putImage(regions[i], request.Regions[i], box, box.Width, box.Height, result.Pixels[offset:end:end])
			offset = end
		}
		value["regions"] = regions
	}
	return BackendResult{Value: value, ScreenPixelsRead: uint64(len(result.Pixels))}, nil
}

func putImage(value map[string]any, region capture.ReferenceRegion, box capture.PixelRegion, width, height int, pixels []uint32) {
	value["region"] = map[string]any{"x": region.X, "y": region.Y, "w": region.Width, "h": region.Height}
	value["physicalRegion"] = map[string]any{"left": box.Left, "top": box.Top, "width": box.Width, "height": box.Height}
	value["image"] = map[string]any{"width": width, "height": height, "encoding": "rgb24-packed", "pixels": pixels}
}

// ParseScreenRequest is shared by the isolated Observer and the resident
// broker. The latter authorizes only the arguments of the pending call.
func ParseScreenRequest(operation string, arguments map[string]any, maxPixels uint64) (capture.RegionRequest, error) {
	if operation == "readRegion" {
		return ParseScreenRegion(arguments, maxPixels)
	}
	if operation != "readRegions" || len(arguments) != 2 || arguments["sampling"] != "native" {
		return capture.RegionRequest{}, errors.New("readRegions requires exactly regions and native sampling")
	}
	list, ok := arguments["regions"].([]any)
	if !ok || len(list) < 1 || len(list) > regionbatch.MaxRegions {
		return capture.RegionRequest{}, fmt.Errorf("readRegions requires 1 through %d rectangles", regionbatch.MaxRegions)
	}
	req := capture.RegionRequest{Regions: make([]capture.ReferenceRegion, len(list)), Sampling: capture.SamplingNative, MaxPixels: maxPixels}
	for i, item := range list {
		box, ok := item.(map[string]any)
		if !ok || len(box) != 4 {
			return capture.RegionRequest{}, fmt.Errorf("region %d requires exactly x, y, w, and h", i)
		}
		region, err := parseRectangle(box)
		if err != nil {
			return capture.RegionRequest{}, fmt.Errorf("region %d: %w", i, err)
		}
		req.Regions[i] = region
	}
	if err := regionbatch.Validate(req); err != nil {
		return capture.RegionRequest{}, err
	}
	return req, nil
}

func ParseScreenRegion(arguments map[string]any, maxPixels uint64) (capture.RegionRequest, error) {
	required := []string{"x", "y", "w", "h", "sampling"}
	if len(arguments) != len(required) {
		return capture.RegionRequest{}, errors.New("readRegion requires exactly x, y, w, h, and sampling")
	}
	for _, name := range required {
		if _, exists := arguments[name]; !exists {
			return capture.RegionRequest{}, fmt.Errorf("readRegion is missing %s", name)
		}
	}
	region, err := parseRectangle(arguments)
	if err != nil {
		return capture.RegionRequest{}, err
	}
	sampling, ok := arguments["sampling"].(string)
	if !ok || (sampling != string(capture.SamplingReference) && sampling != string(capture.SamplingNative)) {
		return capture.RegionRequest{}, errors.New("sampling must equal reference or native")
	}
	request := capture.RegionRequest{
		Region:   region,
		Sampling: capture.Sampling(sampling), MaxPixels: maxPixels,
	}
	if request.Sampling == capture.SamplingReference && uint64(region.Width)*uint64(region.Height) > maxPixels {
		return capture.RegionRequest{}, fmt.Errorf("readRegion requests %d reference pixels, limit is %d", uint64(region.Width)*uint64(region.Height), maxPixels)
	}
	return request, nil
}

func parseRectangle(arguments map[string]any) (capture.ReferenceRegion, error) {
	x, err := nonNegativeInt64(arguments["x"], "x")
	if err != nil {
		return capture.ReferenceRegion{}, err
	}
	y, err := nonNegativeInt64(arguments["y"], "y")
	if err != nil {
		return capture.ReferenceRegion{}, err
	}
	width, err := positiveInt64(arguments["w"], "w")
	if err != nil {
		return capture.ReferenceRegion{}, err
	}
	height, err := positiveInt64(arguments["h"], "h")
	if err != nil {
		return capture.ReferenceRegion{}, err
	}
	if x >= capture.ReferenceWidth || y >= capture.ReferenceHeight || width > capture.ReferenceWidth || height > capture.ReferenceHeight {
		return capture.ReferenceRegion{}, errors.New("rectangle outside the reference frame")
	}
	r := capture.ReferenceRegion{X: int(x), Y: int(y), Width: int(width), Height: int(height)}
	return r, r.Validate()
}

func validateScreenRegionResult(result capture.RegionResult, request capture.RegionRequest) error {
	if request.Regions != nil {
		if result.Foreground.ObservedAt.IsZero() {
			return errors.New("missing batch capture time")
		}
		if err := regionbatch.Verify(request, result); err != nil {
			return err
		}
		for _, v := range result.Pixels {
			if v > 0xffffff {
				return errors.New("batch pixel is outside RGB24")
			}
		}
		return nil
	}
	if result.PhysicalRegions != nil {
		return errors.New("batch metadata returned for a single region")
	}
	if result.FrameWidth <= 0 || result.FrameHeight <= 0 ||
		result.ImageWidth <= 0 || result.ImageHeight <= 0 {
		return errors.New("captured frame and image dimensions must be positive")
	}
	if len(result.Pixels) != result.ImageWidth*result.ImageHeight {
		return errors.New("captured pixel count does not match image dimensions")
	}
	if uint64(len(result.Pixels)) > request.MaxPixels {
		return errors.New("captured pixel count exceeds the authorized limit")
	}
	if request.Sampling == capture.SamplingReference &&
		(result.ImageWidth != request.Region.Width || result.ImageHeight != request.Region.Height) {
		return errors.New("reference sampling output does not match the requested reference dimensions")
	}
	if request.Sampling == capture.SamplingNative &&
		(result.ImageWidth != result.PhysicalRegion.Width || result.ImageHeight != result.PhysicalRegion.Height) {
		return errors.New("native sampling output does not match the physical region dimensions")
	}
	if result.PhysicalRegion.Left < 0 || result.PhysicalRegion.Top < 0 ||
		result.PhysicalRegion.Width <= 0 || result.PhysicalRegion.Height <= 0 ||
		result.PhysicalRegion.Left+result.PhysicalRegion.Width > result.FrameWidth ||
		result.PhysicalRegion.Top+result.PhysicalRegion.Height > result.FrameHeight {
		return errors.New("captured physical region is outside the frame")
	}
	wantViewport, wantPhysical, err := capture.MapReferenceRegion(result.FrameWidth, result.FrameHeight, request.Region)
	if err != nil {
		return fmt.Errorf("remap captured reference region: %w", err)
	}
	if result.Viewport != wantViewport || result.PhysicalRegion != wantPhysical {
		return errors.New("captured viewport or physical region does not match the reference mapping")
	}
	return nil
}

func sameProcessIdentity(left, right ProcessIdentity) bool {
	return left.PID == right.PID &&
		left.CreationTimeWindows == right.CreationTimeWindows &&
		strings.EqualFold(left.ImagePath, right.ImagePath) &&
		strings.EqualFold(left.ImageSHA256, right.ImageSHA256)
}
