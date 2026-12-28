// Package ocraction owns raw-text OCR Action manifests and their image preparation.
package ocraction

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/imagefx"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

const maxManifestBytes = 32 << 10
const MaxLinePixels = 65_536

type Config struct {
	Preprocessing        json.RawMessage         `json:"preprocessing,omitempty"`
	FX                   *imagefx.Plan           `json:"-"`
	SchemaVersion        uint32                  `json:"schemaVersion"`
	Title                string                  `json:"title"`
	InputSchema          string                  `json:"inputSchema"`
	OutputSchema         string                  `json:"outputSchema"`
	ReferenceRegion      capture.ReferenceRegion `json:"referenceRegion"`
	Sampling             capture.Sampling        `json:"sampling"`
	MaxPixels            uint64                  `json:"maxPixels"`
	CharacterConstraint  string                  `json:"characterConstraint"`
	PixelFilter          *PixelFilter            `json:"pixelFilter,omitempty"`
	CropDecisionActionID string                  `json:"cropDecisionActionId,omitempty"`
	Cascade              *CascadeConfig          `json:"cascade,omitempty"`
}

type CascadeConfig struct {
	NativeCaptureMaxPixels uint64          `json:"nativeCaptureMaxPixels"`
	DecisionActionID       string          `json:"decisionActionId"`
	DecisionAcceptedPath   string          `json:"decisionAcceptedPath"`
	DecisionStatePath      string          `json:"decisionStatePath"`
	UnknownState           string          `json:"unknownState"`
	Primary                RouteConfig     `json:"primary"`
	Gate                   GateConfig      `json:"gate"`
	Recovery               RouteConfig     `json:"recovery"`
	RecoveryAllowedStates  []string        `json:"recoveryAllowedStates"`
	Validator              ValidatorConfig `json:"validator"`
}

type RouteConfig struct {
	ID             string `json:"id"`
	TopPermille    int    `json:"topPermille"`
	BottomPermille int    `json:"bottomPermille"`
}

type GateConfig struct {
	TopPermille                    int     `json:"topPermille"`
	BottomPermille                 int     `json:"bottomPermille"`
	OrangeThreshold                int     `json:"orangeThreshold"`
	CenterLeftPermille             int     `json:"centerLeftPermille"`
	CenterRightPermille            int     `json:"centerRightPermille"`
	MinimumCenterOrangeRatio       float64 `json:"minimumCenterOrangeRatio"`
	LowOrangeThreshold             int     `json:"lowOrangeThreshold"`
	ActiveColumnPixelRatio         float64 `json:"activeColumnPixelRatio"`
	MaximumActiveOrangeColumnRatio float64 `json:"maximumActiveOrangeColumnRatio"`
	HorizontalEdgeThreshold        int     `json:"horizontalEdgeThreshold"`
	MinimumHorizontalEdgeRatio     float64 `json:"minimumHorizontalEdgeRatio"`
}

type ValidatorConfig struct {
	TriggerState  string      `json:"triggerState"`
	RequiredState string      `json:"requiredState"`
	Route         RouteConfig `json:"route"`
}

type PixelFilter struct {
	Mode              string `json:"mode"`
	MinRed            int    `json:"minRed"`
	MinGreen          int    `json:"minGreen"`
	MaxBlue           int    `json:"maxBlue"`
	MinRedMinusBlue   int    `json:"minRedMinusBlue"`
	MinGreenMinusBlue int    `json:"minGreenMinusBlue"`
}

func (f PixelFilter) Validate() error {
	if f.Mode != "rgb-threshold" {
		return errors.New("OCR Action pixelFilter mode must equal rgb-threshold")
	}
	for label, value := range map[string]int{
		"minRed": f.MinRed, "minGreen": f.MinGreen, "maxBlue": f.MaxBlue,
		"minRedMinusBlue": f.MinRedMinusBlue, "minGreenMinusBlue": f.MinGreenMinusBlue,
	} {
		if value < 0 || value > 255 {
			return fmt.Errorf("OCR Action pixelFilter %s must be from 0 through 255", label)
		}
	}
	return nil
}

// Apply replaces pixels outside the declared generic RGB threshold with black.
// The Rule owns the threshold values; this package has no HUD or game semantics.
func (f PixelFilter) Apply(rgb []byte) (int, error) {
	if len(rgb)%3 != 0 {
		return 0, errors.New("OCR Action pixelFilter requires packed RGB24 pixels")
	}
	filtered := 0
	for index := 0; index < len(rgb); index += 3 {
		red := int(rgb[index])
		green := int(rgb[index+1])
		blue := int(rgb[index+2])
		keep := red >= f.MinRed && green >= f.MinGreen && blue <= f.MaxBlue && red-blue >= f.MinRedMinusBlue && green-blue >= f.MinGreenMinusBlue
		if keep {
			continue
		}
		rgb[index] = 0
		rgb[index+1] = 0
		rgb[index+2] = 0
		filtered++
	}
	return filtered, nil
}

func Load(root string) (Config, error) {
	return LoadForRule(root, "")
}

func LoadForRule(root, ruleRoot string) (Config, error) {
	if root == "" || !filepath.IsAbs(root) {
		return Config{}, errors.New("OCR Action root must be absolute")
	}
	name := filepath.Join(root, "manifest.json")
	info, err := os.Stat(name)
	if err != nil {
		return Config{}, fmt.Errorf("stat OCR Action manifest: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > maxManifestBytes {
		return Config{}, fmt.Errorf("OCR Action manifest must be a regular file at most %d bytes", maxManifestBytes)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return Config{}, fmt.Errorf("read OCR Action manifest: %w", err)
	}
	if err := strictjson.Validate(data); err != nil {
		return Config{}, fmt.Errorf("OCR Action manifest must be strict JSON: %w", err)
	}
	var config Config
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return Config{}, fmt.Errorf("decode OCR Action manifest: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return Config{}, errors.New("OCR Action manifest contains multiple JSON values")
	}
	if err := config.Validate(root); err != nil {
		return Config{}, err
	}
	config.FX, err = imagefx.Load(ruleRoot, config.Preprocessing, false)
	if err != nil {
		return Config{}, err
	}
	return config, nil
}

func (c Config) Validate(root string) error {
	if c.SchemaVersion != 2 && c.SchemaVersion != 3 {
		return errors.New("OCR Action manifest schemaVersion must equal 2 or 3")
	}
	if strings.TrimSpace(c.Title) == "" || strings.TrimSpace(c.Title) != c.Title {
		return errors.New("OCR Action title must be non-empty and canonical")
	}
	for label, name := range map[string]string{"inputSchema": c.InputSchema, "outputSchema": c.OutputSchema} {
		if filepath.Base(name) != name || filepath.Ext(name) != ".json" {
			return fmt.Errorf("OCR Action %s must be one canonical JSON filename", label)
		}
		if info, err := os.Stat(filepath.Join(root, name)); err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("OCR Action %s must reference an existing regular file", label)
		}
	}
	if err := c.ReferenceRegion.Validate(); err != nil {
		return fmt.Errorf("OCR Action referenceRegion: %w", err)
	}
	if c.Sampling != capture.SamplingReference {
		return errors.New("OCR Action sampling must equal reference")
	}
	if c.MaxPixels == 0 || c.MaxPixels > MaxLinePixels {
		return errors.New("OCR Action maxPixels must be from 1 through 65536")
	}
	if c.ReferenceRegion.Width*c.ReferenceRegion.Height > int(c.MaxPixels) {
		return errors.New("OCR Action reference region exceeds maxPixels at reference density")
	}
	if c.CharacterConstraint != "none" && c.CharacterConstraint != "digits" {
		return errors.New("OCR Action characterConstraint must equal none or digits")
	}
	if c.Preprocessing != nil && (c.PixelFilter != nil || c.Cascade != nil) {
		return errors.New("OCR preprocessing cannot be combined with pixelFilter or cascade")
	}
	if c.PixelFilter != nil {
		if err := c.PixelFilter.Validate(); err != nil {
			return err
		}
	}
	if c.CropDecisionActionID != "" && (!ValidDecisionActionID(c.CropDecisionActionID) || c.Cascade != nil) {
		return errors.New("OCR Action cropDecisionActionId must be canonical and cannot be used with a cascade")
	}
	if c.SchemaVersion == 2 && c.Cascade != nil {
		return errors.New("OCR Action cascade requires manifest schemaVersion 3")
	}
	if c.SchemaVersion == 3 {
		if c.Cascade == nil {
			return errors.New("OCR Action manifest schemaVersion 3 requires cascade")
		}
		if c.PixelFilter != nil {
			return errors.New("OCR Action cascade cannot also declare pixelFilter")
		}
		if err := c.Cascade.Validate(); err != nil {
			return fmt.Errorf("OCR Action cascade: %w", err)
		}
	}
	return nil
}
