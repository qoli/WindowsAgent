package actionlaunch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/ocraction"
	"github.com/qoli/WindowsAgent/internal/ocrregionsaction"
	"github.com/qoli/WindowsAgent/internal/ocrworker"
	"github.com/qoli/WindowsAgent/internal/puredecision"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

type ocrCropChoice struct {
	Crop        *capture.ReferenceRegion `json:"crop"`
	RegionIndex *int                     `json:"regionIndex,omitempty"`
	Reason      string                   `json:"reason"`
}

func (e *Executor) runOCRDecision(ctx context.Context, parent rules.Action, id string, inputs map[string]any) (json.RawMessage, error) {
	action, err := (scriptlaunch.Invocation{Capability: id, Snapshot: e.snapshot}).ResolveAction(e.rules)
	if err != nil {
		return nil, fmt.Errorf("resolve OCR decision Action %q: %w", id, err)
	}
	if action.RuleID != parent.RuleID || action.Runtime != rules.PureDecisionRuntimeV1 ||
		action.Exposure != rules.ActionExposureInternal || action.Execution.Completion != rules.CompletionReturn {
		return nil, errors.New("OCR decision Action must be an internal same-Rule finite pure decision Action")
	}
	pkg, err := scriptpackage.Load(action.Root, action.ID)
	if err != nil {
		return nil, fmt.Errorf("load OCR decision Action %q: %w", id, err)
	}
	output, err := puredecision.Run(ctx, pkg, inputs)
	if err != nil {
		return nil, fmt.Errorf("run OCR decision Action %q: %w", id, err)
	}
	return output, nil
}

func (e *Executor) chooseOCRCrop(ctx context.Context, parent rules.Action, id string, inputs map[string]any) (ocrCropChoice, error) {
	output, err := e.runOCRDecision(ctx, parent, id, inputs)
	if err != nil {
		return ocrCropChoice{}, err
	}
	var choice ocrCropChoice
	if err := json.Unmarshal(output, &choice); err != nil {
		return ocrCropChoice{}, fmt.Errorf("decode OCR crop decision: %w", err)
	}
	if choice.Reason == "" {
		return ocrCropChoice{}, errors.New("OCR crop decision requires a reason")
	}
	return choice, nil
}

func referenceCrop(parent, crop capture.ReferenceRegion) capture.ReferenceRegion {
	crop.X += parent.X
	crop.Y += parent.Y
	return crop
}

func (e *Executor) refineOCRLine(
	ctx context.Context, action rules.Action, config ocrregionsaction.Config,
	image ocraction.RGBImage, regions []map[string]any, parameters map[string]any, capturedAt time.Time, identity string,
) (map[string]any, error) {
	refinement := config.LineRefinement
	if image.Width != config.ReferenceRegion.Width || image.Height != config.ReferenceRegion.Height {
		return nil, errors.New("OCR line refinement requires a reference-density image")
	}
	// The crop decision receives region metadata, not the larger captured raster
	// or the diagnostic pixel strips stored in the outer Action result.
	candidates := make([]any, len(regions))
	for i, region := range regions {
		candidates[i] = map[string]any{
			"points": region["points"], "detectionConfidence": region["detectionConfidence"],
			"text": region["text"], "recognitionConfidence": region["recognitionConfidence"],
		}
	}
	begin := time.Now()
	choice, err := e.chooseOCRCrop(ctx, action, refinement.DecisionActionID, map[string]any{
		"window":     map[string]any{"width": image.Width, "height": image.Height},
		"candidates": candidates,
		"parameters": parameters,
	})
	if err != nil {
		return nil, err
	}
	evidence := map[string]any{
		"decisionActionId": refinement.DecisionActionID, "reason": choice.Reason,
		"localizationMs": float64(time.Since(begin).Microseconds()) / 1000,
	}
	if choice.Crop == nil {
		if choice.RegionIndex != nil {
			return nil, errors.New("OCR line refinement selected a region without a crop")
		}
		return evidence, nil
	}
	if choice.RegionIndex == nil || *choice.RegionIndex < 0 || *choice.RegionIndex >= len(regions) {
		return nil, errors.New("OCR line refinement region index is outside the detected regions")
	}
	crop := *choice.Crop
	line, err := image.SubImage(crop.X, crop.Y, crop.Width, crop.Height)
	if err != nil {
		return nil, err
	}
	if line.Width*line.Height > ocraction.MaxLinePixels {
		return nil, errors.New("OCR refinement crop exceeds the line recognition pixel budget")
	}
	if refinement.PixelFilter != nil {
		filtered, err := refinement.PixelFilter.Apply(line.RGB)
		if err != nil {
			return nil, fmt.Errorf("preprocess OCR line refinement: %w", err)
		}
		evidence["filteredPixelCount"] = filtered
	}
	result, err := e.ocr.Recognize(ctx, action.RuleID, refinement.RuntimeProfile, ocrworker.Request{
		Snapshot: e.snapshot, RequestID: "ocr-line-refinement-" + identity, ArtifactID: "screen-region-" + identity,
		CapturedAt: capturedAt, Width: line.Width, Height: line.Height, RGB: line.RGB,
		CharacterConstraint: ocrworker.CharacterConstraintNone,
	})
	if err != nil {
		return nil, fmt.Errorf("run resident OCR refinement profile %s: %w", refinement.RuntimeProfile, err)
	}
	evidence["regionIndex"] = *choice.RegionIndex
	evidence["referenceRegion"] = referenceCrop(config.ReferenceRegion, crop)
	evidence["observation"] = result
	return evidence, nil
}
