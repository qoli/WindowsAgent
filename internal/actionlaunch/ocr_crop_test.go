package actionlaunch

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/ocrworker"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
)

type refinementOCR struct {
	sequenceOCRRecognizer
	regions       []ocrworker.TextRegion
	broadRequests []ocrworker.Request
	lineProfile   string
	wrongArtifact bool
}

func (r *refinementOCR) DetectTextRegions(_ context.Context, _, _ string, request ocrworker.Request) (ocrworker.TextRegionsResult, error) {
	r.broadRequests = append(r.broadRequests, request)
	return ocrworker.TextRegionsResult{
		Regions: r.regions,
		Evidence: ocrworker.Evidence{
			CapturedAt: request.CapturedAt, ArtifactID: request.ArtifactID, Width: request.Width, Height: request.Height,
		},
	}, nil
}

func (r *refinementOCR) Recognize(ctx context.Context, ruleID, profile string, request ocrworker.Request) (ocrworker.Result, error) {
	r.lineProfile = profile
	result, err := r.sequenceOCRRecognizer.Recognize(ctx, ruleID, profile, request)
	if r.wrongArtifact {
		result.Evidence.ArtifactID = "different-frame"
	}
	return result, err
}

func detectedText(text string, x, y, w, h, confidence float64) ocrworker.TextRegion {
	return ocrworker.TextRegion{
		Text: text, DetectionConfidence: confidence, RecognitionConfidence: .98,
		Points: []ocrworker.TextRegionPoint{{X: x, Y: y}, {X: x + w, Y: y}, {X: x + w, Y: y + h}, {X: x, Y: y + h}},
	}
}

func TestNamedDockingRangeReadsOnlyTheSelectedSameFrameLine(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := rules.New(root)
	if err != nil {
		t.Fatal(err)
	}
	name := detectedText("TEST TERMINAL", 50, 100, 140, 20, .86)
	wrap := []ocrworker.TextRegion{detectedText("TEST", 50, 80, 70, 17, .86), detectedText("TERMINAL", 52, 100, 90, 20, .86)}
	below := detectedText("749km", 68, 127, 62, 20, .87)
	above := detectedText("7.50km", 130, 76, 60, 20, .85)
	altitude := detectedText("848km", 136, 49, 54, 19, .88)
	merged := detectedText("10.0km848km", 68, 126, 130, 25, .62)
	for _, test := range []struct {
		name       string
		regions    []ocrworker.TextRegion
		line       string
		wantState  string
		wantReason string
		wantMeters float64
		wantCrop   bool
		wantError  string
	}{
		{"wrapped exact name and isolated decimal", append(wrap, below), "7.49km", "ALLOWED", "DISPLAY_DISTANCE_BELOW_THRESHOLD", 7490, true, ""},
		{"flush above exactly at the gate", []ocrworker.TextRegion{name, above}, "7.50km", "DENIED", "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD", 7500, true, ""},
		{"joined detector box", []ocrworker.TextRegion{name, merged}, "10.0km", "DENIED", "DISPLAY_DISTANCE_AT_OR_ABOVE_THRESHOLD", 10000, true, ""},
		{"detached altitude alone", []ocrworker.TextRegion{name, altitude}, "", "UNKNOWN", "DISTANCE_TEXT_INVALID", 0, false, ""},
		{"ambiguous current ranges", []ocrworker.TextRegion{name, above, below}, "", "UNKNOWN", "DISTANCE_TEXT_AMBIGUOUS", 0, false, ""},
		{"unconfirmed name", []ocrworker.TextRegion{below}, "", "UNKNOWN", "TARGET_NAME_UNCONFIRMED", 0, false, ""},
		{"incomplete line rejects the broad reading", []ocrworker.TextRegion{name, above}, "7.50", "UNKNOWN", "DISTANCE_TEXT_INVALID", 0, true, ""},
		{"line worker failure is terminal", []ocrworker.TextRegion{name, above}, "", "", "", 0, true, "fixture OCR failure"},
		{"line response from another artifact is terminal", []ocrworker.TextRegion{name, above}, "7.49km", "", "", 0, true, "different captured frame"},
	} {
		t.Run(test.name, func(t *testing.T) {
			foregroundInfo := foreground.Info{ObservedAt: time.Now().UTC(), ProcessID: 42, ExecutableName: "EliteDangerous64.exe"}
			pixels := make([]uint32, 490*534)
			for i := range pixels {
				pixels[i] = 0xEEA008
			}
			capturer := &countingRegionCapturer{result: capture.RegionResult{
				Pixels: pixels, ImageWidth: 490, ImageHeight: 534, FrameWidth: 1920, FrameHeight: 1080, Foreground: foregroundInfo,
			}}
			worker := &refinementOCR{regions: test.regions, sequenceOCRRecognizer: sequenceOCRRecognizer{texts: []string{test.line}}}
			if test.wantError == "fixture OCR failure" {
				worker.failAt = 1
			}
			worker.wrongArtifact = test.wantError == "different captured frame"
			executor, err := New(store, fakeObservationExecutor{}, capturer, worker, fakeInputExecutor{}, fakePointerExecutor{}, func() (foreground.Info, error) { return foregroundInfo, nil })
			if err != nil {
				t.Fatal(err)
			}
			result, err := executor.RunAction(context.Background(), scriptlaunch.Invocation{
				Capability: "elite-dangerous/request-docking-range", Inputs: map[string]any{"targetName": "Test Terminal"},
			})
			if len(capturer.requests) != 1 || len(worker.broadRequests) != 1 {
				t.Fatalf("capture count=%d, detector count=%d", len(capturer.requests), len(worker.broadRequests))
			}
			if test.wantCrop {
				if len(worker.requests) != 1 || worker.lineProfile != "ocr/w480" {
					t.Fatalf("line read count=%d, profile=%q", len(worker.requests), worker.lineProfile)
				}
				line, broad := worker.requests[0], worker.broadRequests[0]
				if line.ArtifactID != broad.ArtifactID || !line.CapturedAt.Equal(broad.CapturedAt) || line.Height > 22 || line.Width >= 100 || line.RGB[0] != 0xEE {
					t.Fatal("line raster or provenance differs from the selected crop in the detector capture")
				}
			} else if len(worker.requests) != 0 {
				t.Fatalf("unrelated line read: %d", len(worker.requests))
			}
			if test.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
					t.Fatalf("wanted terminal worker error, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var out struct {
				DistanceSource      string
				RequestDockingRange struct {
					State          string
					DistanceMeters *float64
					Evidence       struct{ Reason string }
				}
			}
			if err := json.Unmarshal(result.Output, &out); err != nil {
				t.Fatal(err)
			}
			got := out.RequestDockingRange
			if out.DistanceSource != "FORWARD_NAMED_TARGET_HUD_OCR" || got.State != test.wantState || got.Evidence.Reason != test.wantReason {
				t.Fatalf("range output = %s", result.Output)
			}
			if test.wantMeters == 0 && got.DistanceMeters != nil || test.wantMeters != 0 && (got.DistanceMeters == nil || *got.DistanceMeters != test.wantMeters) {
				t.Fatalf("unexpected distance: %s", result.Output)
			}
		})
	}
}
