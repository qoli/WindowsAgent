package actionlaunch

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/ocrworker"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
)

type fxFixture struct {
	fail bool
}

func (f *fxFixture) observe(rule, profile string, r ocrworker.Request, regions bool) (ocrworker.Evidence, error) {
	if r.Snapshot == nil || !ruleinventory.ValidHash(r.Snapshot.Version().Generation) || rule != "OverlayDemo.exe" || r.FX == nil || len(r.FX.Recognition) != 1 || r.FX.Recognition[0].Filter != "stretch.fx" ||
		r.FX.Recognition[0].Backend != "cpu" || r.RGB[0] != 70 || r.RGB[1] != 80 || r.RGB[2] != 90 {
		return ocrworker.Evidence{}, errors.New("missing pinned FX plan or changed source")
	}
	if f.fail {
		return ocrworker.Evidence{}, errors.New("OCR_PREPROCESSING_FAILED")
	}
	plan, _ := json.Marshal(r.FX)
	fx := &ocrworker.Preprocessing{PlanSHA256: ruleinventory.Hash(plan), Detection: []ocrworker.PassEvidence{}}
	count := 1
	if regions {
		if profile != "ocr/text-regions" || len(r.FX.Detection) != 1 || r.FX.Detection[0].Parameters["low"] != 108 {
			return ocrworker.Evidence{}, errors.New("invalid detector plan")
		}
		d := r.FX.Detection[0]
		fx.Detection = append(fx.Detection, ocrworker.PassEvidence{Filter: d.Filter, Backend: d.Backend, SourceSHA256: d.SourceSHA256, OutputSHA256: ruleinventory.Hash(r.RGB), Images: 1})
		count = 0
	} else if profile != "ocr/w480" || len(r.FX.Detection) != 0 {
		return ocrworker.Evidence{}, errors.New("invalid line plan")
	}
	p := r.FX.Recognition[0]
	fx.Recognition = []ocrworker.PassEvidence{{Filter: p.Filter, Backend: p.Backend, SourceSHA256: p.SourceSHA256, OutputSHA256: ruleinventory.Hash(nil), Images: count}}
	return ocrworker.Evidence{ArtifactID: r.ArtifactID, CapturedAt: r.CapturedAt, RGBSHA256: ruleinventory.Hash(r.RGB), Preprocessing: fx}, nil
}
func (f *fxFixture) Recognize(_ context.Context, rule, profile string, r ocrworker.Request) (ocrworker.Result, error) {
	ev, err := f.observe(rule, profile, r, false)
	return ocrworker.Result{Evidence: ev, Model: ocrworker.Model{Provider: "DirectML"}}, err
}
func (f *fxFixture) DetectTextRegions(_ context.Context, rule, profile string, r ocrworker.Request) (ocrworker.TextRegionsResult, error) {
	ev, err := f.observe(rule, profile, r, true)
	return ocrworker.TextRegionsResult{Evidence: ev, Models: ocrworker.TextRegionsModels{Provider: "DirectML"}}, err
}

func TestFXActions(t *testing.T) {
	exerciseFXActions(t, "")
}

// With an explicit bundle, exercise both real workers and residency in a
// signed-in Windows session. Only capture and foreground are fixture inputs.
func TestFXDirectML(t *testing.T) {
	root := os.Getenv("PPOCR_FX_RUNTIME")
	if root == "" {
		t.Skip("PPOCR_FX_RUNTIME is unset")
	}
	exerciseFXActions(t, root)
}

func exerciseFXActions(t *testing.T, runtimeRoot string) {
	t.Helper()
	const exe = "OverlayDemo.exe"
	root := t.TempDir()
	rule := filepath.Join(root, exe)
	if err := os.CopyFS(rule, os.DirFS("../../docs/examples/ocr-fx")); err != nil {
		t.Fatal(err)
	}
	store, err := rules.New(root)
	if err != nil {
		t.Fatal(err)
	}
	fg := foreground.Info{ExecutableName: exe, ProcessID: 123, ObservedAt: time.Now().UTC()}
	cap := &countingRegionCapturer{}
	mock := &fxFixture{}
	var worker ocrworker.Recognizer = mock
	if runtimeRoot != "" {
		manager, err := ocrworker.NewManager(store, runtimeRoot, slog.Default())
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := manager.Close(); err != nil {
				t.Error(err)
			}
		}()
		worker = manager
	}
	executor, err := New(store, fakeObservationExecutor{}, cap, worker, fakeInputExecutor{}, fakePointerExecutor{}, func() (foreground.Info, error) { return fg, nil })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	for _, item := range []struct {
		id      string
		w, h    int
		regions bool
	}{{"demo/line", 320, 40, false}, {"demo/labels", 480, 240, true}} {
		pixels := make([]uint32, item.w*item.h)
		for i := range pixels {
			pixels[i] = 0x46505A
		}
		cap.result = capture.RegionResult{
			Pixels: pixels, ImageWidth: item.w, ImageHeight: item.h, FrameWidth: 1920, FrameHeight: 1080, Foreground: fg,
			PhysicalRegion: capture.PixelRegion{Left: 160, Top: 120, Width: item.w, Height: item.h},
		}
		inv := scriptlaunch.Invocation{Capability: item.id, Inputs: map[string]any{}}
		res, err := executor.RunAction(ctx, inv)
		if err != nil {
			t.Fatal(err)
		}
		var o struct {
			Evidence struct {
				FX *ocrworker.Preprocessing `json:"preprocessing"`
			} `json:"evidence"`
			Model   ocrworker.Model             `json:"model"`
			Models  ocrworker.TextRegionsModels `json:"models"`
			Regions []ocrworker.TextRegion      `json:"regions"`
		}
		if err := json.Unmarshal(res.Output, &o); err != nil {
			t.Fatal(err)
		}
		fx := o.Evidence.FX
		if res.ActionID != item.id || res.RuleID != exe || fx == nil || !ruleinventory.ValidHash(fx.PlanSHA256) || len(fx.Recognition) != 1 || fx.Recognition[0].Backend != "cpu" {
			t.Fatal(string(res.Output))
		}
		if item.regions {
			if o.Models.Provider != "DirectML" || len(fx.Detection) != 1 || fx.Detection[0].Backend != "d3d11" || fx.Recognition[0].Images != len(o.Regions) {
				t.Fatal(string(res.Output))
			}
		} else if o.Model.Provider != "DirectML" || len(fx.Detection) != 0 || fx.Recognition[0].Images != 1 {
			t.Fatal(string(res.Output))
		}
		t.Log(res.Runtime, fx.PlanSHA256, "lines", fx.Recognition[0].Images)
		if runtimeRoot == "" {
			mock.fail = true
			n := len(cap.requests)
			_, err = executor.RunAction(ctx, inv)
			if err == nil || !strings.Contains(err.Error(), "OCR_PREPROCESSING_FAILED") || len(cap.requests) != n+1 {
				t.Fatal("failure must be terminal", err)
			}
			mock.fail = false
		}
	}
	// Compilation must finish before capture.
	n := len(cap.requests)
	if err := os.WriteFile(filepath.Join(rule, "Filters", "stretch.fx"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = executor.RunAction(ctx, scriptlaunch.Invocation{Capability: "demo/line", Inputs: map[string]any{}})
	if err == nil || !strings.Contains(err.Error(), "stretch.fx") || len(cap.requests) != n {
		t.Fatal("invalid script reached capture", err)
	}
}
