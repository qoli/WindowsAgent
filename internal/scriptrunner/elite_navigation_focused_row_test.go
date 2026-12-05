package scriptrunner

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

const (
	navigationFocusX      = 956
	navigationFocusY      = 416
	navigationFocusWidth  = 166
	navigationFocusHeight = 393
	navigationFocusTime   = "2026-08-08T01:02:03Z"
)

type navigationFocusedRowBroker struct {
	pixels []any
	calls  []fixtureObserverCall
}

func (b *navigationFocusedRowBroker) BlobPath(context.Context, map[string]any) (string, error) {
	return "", errors.New("unexpected Navigation focus blob request")
}

func (b *navigationFocusedRowBroker) RecordNative(context.Context, NativeRecord) error {
	return errors.New("unexpected Navigation focus native call")
}

func (b *navigationFocusedRowBroker) Call(_ context.Context, namespace, operation string, arguments map[string]any) (any, error) {
	b.calls = append(b.calls, fixtureObserverCall{namespace: namespace, operation: operation, arguments: arguments})
	return map[string]any{
		"sampling": "reference",
		"frame": map[string]any{
			"width": int64(1920), "height": int64(1080), "capturedAt": navigationFocusTime,
			"foreground": map[string]any{"processId": int64(123), "executableName": "EliteDangerous64.exe"},
		},
		"image": map[string]any{
			"width": int64(navigationFocusWidth), "height": int64(navigationFocusHeight),
			"encoding": "rgb24-packed", "pixels": b.pixels,
		},
	}, nil
}

type navigationFocusedRowResult struct {
	State          string
	Reason         string
	CandidateCount int
	Row            *struct {
		Start           int
		End             int
		ReferencePoints [4]struct{ X, Y float64 }
	}
	Evidence struct {
		CapturedAt string
		Frame      struct {
			Foreground struct{ ProcessID int }
		}
	}
}

type navigationHighlight struct {
	centerY     int
	rise        int
	height      int
	left, right int
	color       uint32
}

func navigationHighlightPixels(highlights ...navigationHighlight) []any {
	pixels := make([]any, navigationFocusWidth*navigationFocusHeight)
	for y := range navigationFocusHeight {
		for x := range navigationFocusWidth {
			pixel := uint32(0x382000)
			for _, band := range highlights {
				mid := band.centerY - (x-navigationFocusWidth/2)*band.rise/navigationFocusWidth
				if x >= band.left && x < band.right && y >= mid-band.height/2 && y < mid+band.height/2 {
					pixel = band.color
				}
			}
			// Thin bright and dark strokes interrupt both the background and the fill.
			if x%13 < 2 && y%18 < 10 {
				pixel = 0xfa9512
			}
			if x%17 < 2 && y%15 >= 6 {
				pixel = 0x301b00
			}
			pixels[y*navigationFocusWidth+x] = pixel
		}
	}
	return pixels
}

func TestEliteNavigationFocusedRowClassifiesProjectedBands(t *testing.T) {
	const action = "navigation-focused-row"
	pkg, err := scriptpackage.Load(eliteActionPackageRoot(t, action), "elite-dangerous/"+action)
	if err != nil {
		t.Fatal(err)
	}
	upper := navigationHighlight{centerY: 187, rise: 15, height: 32, right: navigationFocusWidth, color: 0xe08708}
	lower := navigationHighlight{centerY: 229, rise: 16, height: 32, right: navigationFocusWidth, color: 0xb87704}
	first := navigationHighlight{centerY: 32, rise: 7, height: 32, right: navigationFocusWidth, color: 0xffad07}
	for _, tc := range []struct {
		name       string
		highlights []navigationHighlight
		state      string
		reason     string
		count      int
	}{
		{"unique skewed fill", []navigationHighlight{upper}, "FOCUSED", "UNIQUE_HIGHLIGHT_BAND", 1},
		{"first row below a one-line System header", []navigationHighlight{first}, "FOCUSED", "UNIQUE_HIGHLIGHT_BAND", 1},
		{"dim band across three strips", []navigationHighlight{{centerY: 187, rise: 15, height: 32, left: 44, right: navigationFocusWidth, color: 0x774900}}, "FOCUSED", "UNIQUE_HIGHLIGHT_BAND", 1},
		{"two differently lit bands", []navigationHighlight{upper, lower}, "UNKNOWN", "FOCUSED_ROW_NOT_UNIQUE", 2},
		{"bright patch in one strip", []navigationHighlight{{centerY: 187, rise: 15, height: 32, right: 45, color: 0xff9500}}, "UNKNOWN", "FOCUSED_ROW_NOT_VISIBLE", 0},
		{"bright horizontal line", []navigationHighlight{{centerY: 187, rise: 15, height: 4, right: navigationFocusWidth, color: 0xff9500}}, "UNKNOWN", "FOCUSED_ROW_NOT_VISIBLE", 0},
		{"bright line near the top of the list", []navigationHighlight{{centerY: 18, rise: 7, height: 4, right: navigationFocusWidth, color: 0xffad07}}, "UNKNOWN", "FOCUSED_ROW_NOT_VISIBLE", 0},
		{"text and edges only", nil, "UNKNOWN", "FOCUSED_ROW_NOT_VISIBLE", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			broker := &navigationFocusedRowBroker{pixels: navigationHighlightPixels(tc.highlights...)}
			runner, err := New(broker)
			if err != nil {
				t.Fatal(err)
			}
			output, err := runner.Run(context.Background(), pkg, map[string]any{})
			if err != nil {
				t.Fatal(err)
			}
			var result navigationFocusedRowResult
			if err := json.Unmarshal(output, &result); err != nil {
				t.Fatal(err)
			}
			if result.State != tc.state || result.Reason != tc.reason || result.CandidateCount != tc.count || (result.Row != nil) != (tc.count == 1) {
				t.Fatalf("unexpected classification: %s", output)
			}
			if result.Evidence.CapturedAt != navigationFocusTime || result.Evidence.Frame.Foreground.ProcessID != 123 {
				t.Fatalf("unexpected capture evidence: %s", output)
			}
			if result.Row != nil {
				points := result.Row.ReferencePoints
				middleX := float64(navigationFocusX + navigationFocusWidth/2)
				expectedY := float64(navigationFocusY + tc.highlights[0].centerY)
				lineY := func(left, right int) float64 {
					return points[left].Y + (points[right].Y-points[left].Y)*(middleX-points[left].X)/(points[right].X-points[left].X)
				}
				top, bottom := lineY(0, 1), lineY(3, 2)
				if math.Abs((top+bottom)/2-expectedY) > 3 || bottom-top < 27 || bottom-top > 36 || points[0].Y-points[1].Y < 25 {
					t.Fatalf("unexpected projected band: %s", output)
				}
			}
			if len(broker.calls) != 1 || broker.calls[0].namespace != "screen" || broker.calls[0].operation != "readRegion" {
				t.Fatalf("observer calls = %v, want one screen region", broker.calls)
			}
			args := broker.calls[0].arguments
			if args["x"] != int64(navigationFocusX) || args["y"] != int64(navigationFocusY) || args["w"] != int64(navigationFocusWidth) || args["h"] != int64(navigationFocusHeight) || args["sampling"] != "reference" {
				t.Fatalf("observer region = %v", args)
			}
		})
	}
}

func TestEliteNavigationFocusedRowRejectsTruncatedCapture(t *testing.T) {
	const action = "navigation-focused-row"
	pkg, err := scriptpackage.Load(eliteActionPackageRoot(t, action), "elite-dangerous/"+action)
	if err != nil {
		t.Fatal(err)
	}
	runner, err := New(&navigationFocusedRowBroker{pixels: []any{uint32(0xff9000)}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = runner.Run(context.Background(), pkg, map[string]any{})
	var failure *Error
	if !errors.As(err, &failure) || failure.Code != "NAVIGATION_FOCUSED_ROW_EVIDENCE_INVALID" {
		t.Fatalf("truncated capture error = %v", err)
	}
}
