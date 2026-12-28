// Package imagefx resolves reviewed, Rule-owned RGB filters. Only the bounded
// instruction stream crosses the worker boundary, never paths or shader source.
package imagefx

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"

	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

const (
	MaxSourceBytes  = 8192
	MaxInstructions = 96
	MaxPasses       = 3
)

var filename = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}\.fx$`)
var identifier = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]{0,31}$`)

type Pass struct {
	Filter     string         `json:"filter"`
	Backend    string         `json:"backend"`
	Parameters map[string]int `json:"parameters,omitempty"`
}

type Config struct {
	Detection   []Pass `json:"detection,omitempty"`
	Recognition []Pass `json:"recognition,omitempty"`
}

// Decode the optional manifest block separately so explicit null, empty lists,
// misspelled fields and parameter type errors cannot disable preprocessing.
func Parse(raw json.RawMessage, regions bool) (Config, error) {
	var cfg Config
	if raw == nil {
		return cfg, nil
	}
	if err := strictjson.Validate(raw); err != nil {
		return cfg, err
	}
	var stages map[string][]json.RawMessage
	if err := json.Unmarshal(raw, &stages); err != nil || len(stages) == 0 {
		return cfg, errors.New("preprocessing requires a nonempty object")
	}
	for name, list := range stages {
		if name != "recognition" && !(regions && name == "detection") {
			return cfg, fmt.Errorf("unsupported preprocessing stage %q", name)
		}
		if len(list) < 1 || len(list) > MaxPasses {
			return cfg, fmt.Errorf("preprocessing.%s requires 1..%d passes", name, MaxPasses)
		}
		for i, data := range list {
			p, err := parsePass(data)
			if err != nil {
				return cfg, fmt.Errorf("preprocessing.%s[%d]: %w", name, i, err)
			}
			if name == "detection" {
				cfg.Detection = append(cfg.Detection, p)
			} else {
				cfg.Recognition = append(cfg.Recognition, p)
			}
		}
	}
	return cfg, nil
}

func parsePass(data json.RawMessage) (Pass, error) {
	var p Pass
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return p, err
	}
	for k, v := range fields {
		switch k {
		case "filter":
			if err := json.Unmarshal(v, &p.Filter); err != nil {
				return p, err
			}
		case "backend":
			if err := json.Unmarshal(v, &p.Backend); err != nil {
				return p, err
			}
		case "parameters":
			var params map[string]*int
			if err := json.Unmarshal(v, &params); err != nil || params == nil || len(params) > 16 {
				return p, errors.New("parameters must be an object with at most 16 integers")
			}
			p.Parameters = make(map[string]int, len(params))
			for key, value := range params {
				if !identifier.MatchString(key) || value == nil || *value < -65535 || *value > 65535 {
					return p, fmt.Errorf("invalid parameter %q (expected integer -65535..65535)", key)
				}
				p.Parameters[key] = *value
			}
		default:
			return p, fmt.Errorf("unknown pass property %q", k)
		}
	}
	if !filename.MatchString(p.Filter) || ruleinventory.ValidatePath(p.Filter) != nil {
		return p, fmt.Errorf("invalid filter filename %q", p.Filter)
	}
	if p.Backend != "cpu" && p.Backend != "d3d11" {
		return p, errors.New("backend must be cpu or d3d11")
	}
	return p, nil
}

func (c Config) Files() []string {
	var files []string
	seen := map[string]bool{}
	for _, stage := range [][]Pass{c.Detection, c.Recognition} {
		for _, p := range stage {
			if !seen[p.Filter] {
				files = append(files, "Filters/"+p.Filter)
				seen[p.Filter] = true
			}
		}
	}
	return files
}

// Program is a straight-line list of integer operations. Input references
// always point backwards; outputs select the three final channel registers.
type Program struct {
	Pass
	SourceSHA256 string        `json:"sourceSha256"`
	Code         []Instruction `json:"code"`
	Output       [3]int        `json:"output"`
}
type Instruction struct {
	Op string `json:"op"`
	A  int    `json:"a"`
	B  int    `json:"b"`
}
type Plan struct {
	Version     int       `json:"version"`
	Detection   []Program `json:"detection"`
	Recognition []Program `json:"recognition"`
}

func Load(ruleRoot string, raw json.RawMessage, regions bool) (*Plan, error) {
	if raw == nil {
		return nil, nil
	}
	if !filepath.IsAbs(ruleRoot) {
		return nil, errors.New("preprocessing requires an absolute Rule root")
	}
	cfg, err := Parse(raw, regions)
	if err != nil {
		return nil, err
	}
	sources := map[string][]byte{}
	for _, name := range cfg.Files() {
		data, err := ruleinventory.Read(ruleRoot, name, MaxSourceBytes)
		if err != nil {
			return nil, fmt.Errorf("load FX %s: %w", name, err)
		}
		sources[name] = data
	}
	return cfg.Compile(sources)
}

// Compile uses only the Rule-relative sources from a previously selected
// inventory. It never reopens the live workspace after admission.
func (cfg Config) Compile(sources map[string][]byte) (*Plan, error) {
	plan := &Plan{Version: 1, Detection: []Program{}, Recognition: []Program{}}
	for _, s := range []struct {
		passes []Pass
		out    *[]Program
	}{{cfg.Detection, &plan.Detection}, {cfg.Recognition, &plan.Recognition}} {
		for _, p := range s.passes {
			data := sources["Filters/"+p.Filter]
			if len(data) == 0 || len(data) > MaxSourceBytes {
				return nil, fmt.Errorf("missing or oversized FX %s", p.Filter)
			}
			prog, err := compile(p, data)
			if err != nil {
				return nil, fmt.Errorf("compile FX %s: %w", p.Filter, err)
			}
			*s.out = append(*s.out, prog)
		}
	}
	return plan, nil
}
