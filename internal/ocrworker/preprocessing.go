package ocrworker

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/qoli/WindowsAgent/internal/imagefx"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
)

// Evidence is bound to the exact instruction stream (including parameters),
// original RGB digest and ordered, dimension-preserving intermediate results.
type Preprocessing struct {
	PlanSHA256  string         `json:"planSha256"`
	Detection   []PassEvidence `json:"detection"`
	Recognition []PassEvidence `json:"recognition"`
}

type PassEvidence struct {
	Filter       string  `json:"filter"`
	Backend      string  `json:"backend"`
	SourceSHA256 string  `json:"sourceSha256"`
	OutputSHA256 string  `json:"outputSha256"`
	Images       int     `json:"images"`
	ElapsedMS    float64 `json:"elapsedMs"`
}

// A zero count is meaningful when detection found no lines. A zero duration
// is also possible, so absent or null numeric fields must not decode as zero.
func (p *PassEvidence) UnmarshalJSON(data []byte) error {
	type wire PassEvidence
	result := wire{Images: -1, ElapsedMS: -1}
	if err := decodeStrict(data, &result); err != nil {
		return err
	}
	if result.Images < 0 || result.ElapsedMS < 0 {
		return errors.New("OCR preprocessing requires nonnegative images and elapsedMs")
	}
	*p = PassEvidence(result)
	return nil
}

func prepareFX(params map[string]any, method string, plan *imagefx.Plan) (string, string, error) {
	if plan == nil {
		return method, "", nil
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		return "", "", err
	}
	params["preprocessing"] = json.RawMessage(raw)
	return method + "Fx", ruleinventory.Hash(raw), nil
}

// Verify binds public evidence to a pinned plan even when the Recognizer is
// supplied by another implementation. The RPC clients use the original wire
// hash directly, before publishing any result to callers.
func (e *Preprocessing) Verify(plan *imagefx.Plan, lines int) error {
	var hash string
	if plan != nil {
		raw, err := json.Marshal(plan)
		if err != nil {
			return err
		}
		hash = ruleinventory.Hash(raw)
	}
	return e.check(plan, hash, lines)
}

func (e *Preprocessing) check(plan *imagefx.Plan, hash string, lines int) error {
	if plan == nil && e == nil {
		return nil
	}
	if plan == nil || e == nil || e.PlanSHA256 != hash || lines < 0 || lines > 64 {
		return errors.New("OCR worker preprocessing identity mismatch")
	}
	for _, stage := range []struct {
		name    string
		passes  []imagefx.Program
		results []PassEvidence
		images  int
	}{
		{"detection", plan.Detection, e.Detection, 1}, {"recognition", plan.Recognition, e.Recognition, lines},
	} {
		if stage.results == nil || len(stage.results) != len(stage.passes) {
			return fmt.Errorf("OCR worker %s pass count mismatch", stage.name)
		}
		for i, p := range stage.passes {
			r := stage.results[i]
			if r.Filter != p.Filter || r.Backend != p.Backend || r.SourceSHA256 != p.SourceSHA256 ||
				!ruleinventory.ValidHash(r.OutputSHA256) || r.Images != stage.images ||
				(r.Images == 0 && r.OutputSHA256 != ruleinventory.Hash(nil)) ||
				r.ElapsedMS < 0 || math.IsNaN(r.ElapsedMS) || math.IsInf(r.ElapsedMS, 0) {
				return fmt.Errorf("OCR worker %s pass %d evidence mismatch", stage.name, i)
			}
		}
	}
	return nil
}
