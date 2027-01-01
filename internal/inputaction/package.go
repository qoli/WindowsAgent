// Package inputaction executes Rule-owned keyboard Actions and direct key
// requests. Only internal Actions can use the clipboard copy gesture.
package inputaction

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/qoli/WindowsAgent/internal/actionmanifest"
	"github.com/qoli/WindowsAgent/internal/clipboardcopy"
	"github.com/qoli/WindowsAgent/internal/keybinding"
	"github.com/qoli/WindowsAgent/internal/strictjson"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

const (
	ManifestName = "manifest.json"
	maxFileBytes = 1 << 20
)

type Manifest struct {
	RuntimePackageVersion actionmanifest.Version `json:"runtimePackageVersion,omitempty"`
	SchemaVersion         uint32                 `json:"schemaVersion"`
	Version               uint32                 `json:"version"`
	Title                 string                 `json:"title"`
	InputSchema           string                 `json:"inputSchema"`
	OutputSchema          string                 `json:"outputSchema"`
	TaskDocument          string                 `json:"taskDocument,omitempty"`
	BindingSource         BindingSource          `json:"bindingSource"`
	Gesture               Gesture                `json:"gesture"`
	Selector              Selector               `json:"selector"`
	Bindings              map[string]Binding     `json:"bindings"`
	Files                 []string               `json:"files"`
}

const BindingSourceLiteral = keybinding.Literal

type BindingSource struct {
	Type string `json:"type"`
}

type Gesture struct {
	FieldPattern     string `json:"fieldPattern,omitempty"`
	LinePattern      string `json:"linePattern,omitempty"`
	SectionDelimiter string `json:"sectionDelimiter,omitempty"`
	Type             string `json:"type"`
	HoldMS           uint32 `json:"holdMs"`
	HoldMSInputField string `json:"holdMsInputField,omitempty"`
	MinHoldMS        uint32 `json:"minHoldMs,omitempty"`
	MaxHoldMS        uint32 `json:"maxHoldMs,omitempty"`
	LeaseMS          uint32 `json:"leaseMs,omitempty"`
	OperationField   string `json:"operationField,omitempty"`
	LeaseIDField     string `json:"leaseIdField,omitempty"`
}

type Selector struct {
	Constant   string `json:"constant,omitempty"`
	InputField string `json:"inputField,omitempty"`
}

type Binding struct {
	Control  string   `json:"control"`
	Controls []string `json:"controls,omitempty"`
	Key      string   `json:"key"`
}

type Package struct {
	Root           string
	Manifest       Manifest
	InputSchema    []byte
	OutputSchema   []byte
	compiledInput  *jsonschema.Schema
	compiledOutput *jsonschema.Schema
}

// Load validates standalone literal-key packages. Logical controls require an
// explicitly bound Rule and a host-provided resolver registry.
func Load(root string) (*Package, error) {
	return LoadForRule(root, "", keybinding.Registry{})
}

func LoadForRule(root, ruleID string, registry keybinding.Registry) (*Package, error) {
	if root == "" || !filepath.IsAbs(root) {
		return nil, errors.New("input Action package root must be absolute")
	}
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("resolve input Action package root: %w", err)
	}
	manifestBytes, err := readMember(filepath.Join(canonicalRoot, ManifestName))
	if err != nil {
		return nil, fmt.Errorf("read input Action manifest: %w", err)
	}
	var manifest Manifest
	if err := decodeStrict(manifestBytes, &manifest); err != nil {
		return nil, fmt.Errorf("decode input Action manifest: %w", err)
	}
	if err := registry.Check(manifest.BindingSource.Type, ruleID); err != nil {
		return nil, err
	}
	if err := manifest.RuntimePackageVersion.Check(manifestBytes, manifest.Files); err != nil {
		return nil, err
	}
	if err := validateManifest(manifest); err != nil {
		return nil, err
	}
	if err := validateMembers(canonicalRoot, manifest.Files); err != nil {
		return nil, err
	}
	inputSchema, err := readMember(filepath.Join(canonicalRoot, filepath.FromSlash(manifest.InputSchema)))
	if err != nil {
		return nil, err
	}
	outputSchema, err := readMember(filepath.Join(canonicalRoot, filepath.FromSlash(manifest.OutputSchema)))
	if err != nil {
		return nil, err
	}
	compiledInput, err := compileSchema("input.schema.json", inputSchema)
	if err != nil {
		return nil, fmt.Errorf("compile input Action input schema: %w", err)
	}
	compiledOutput, err := compileSchema("output.schema.json", outputSchema)
	if err != nil {
		return nil, fmt.Errorf("compile input Action output schema: %w", err)
	}
	return &Package{
		Root: canonicalRoot, Manifest: manifest, InputSchema: inputSchema, OutputSchema: outputSchema,
		compiledInput: compiledInput, compiledOutput: compiledOutput,
	}, nil
}

func (p *Package) ValidateInput(value any) error {
	if p == nil || p.compiledInput == nil {
		return errors.New("input Action package is required")
	}
	return p.compiledInput.Validate(value)
}

func (p *Package) ValidateOutput(value any) error {
	if p == nil || p.compiledOutput == nil {
		return errors.New("input Action package is required")
	}
	return p.compiledOutput.Validate(value)
}

func validateManifest(manifest Manifest) error {
	if manifest.SchemaVersion != 1 || manifest.Version == 0 {
		return errors.New("input Action manifest schemaVersion must equal 1 and version must be positive")
	}
	if strings.TrimSpace(manifest.Title) == "" || strings.TrimSpace(manifest.Title) != manifest.Title {
		return errors.New("input Action title must be non-empty and canonical")
	}
	required := map[string]string{
		"inputSchema": manifest.InputSchema, "outputSchema": manifest.OutputSchema,
	}
	if manifest.RuntimePackageVersion == 0 {
		required["taskDocument"] = manifest.TaskDocument
	}
	for label, name := range required {
		if !slices.Contains(manifest.Files, name) {
			return fmt.Errorf("files missing %s %q", label, name)
		}
		if name == "" || filepath.IsAbs(name) || filepath.ToSlash(filepath.Clean(name)) != name || strings.Contains(name, "..") {
			return fmt.Errorf("input Action %s must be one canonical relative file", label)
		}
	}
	constant := manifest.Selector.Constant != ""
	field := manifest.Selector.InputField != ""
	if constant == field {
		return errors.New("input Action selector must declare exactly one of constant or inputField")
	}
	if field && strings.TrimSpace(manifest.Selector.InputField) != manifest.Selector.InputField {
		return errors.New("input Action selector inputField must be canonical")
	}
	if len(manifest.Bindings) == 0 {
		return errors.New("input Action bindings must not be empty")
	}
	gesture := manifest.Gesture
	if gesture.Type != clipboardcopy.Gesture && (gesture.FieldPattern != "" || gesture.LinePattern != "" || gesture.SectionDelimiter != "") {
		return errors.New("field projection requires copy-fields")
	}
	switch manifest.Gesture.Type {
	case clipboardcopy.Gesture:
		if manifest.BindingSource.Type != BindingSourceLiteral || manifest.Selector.InputField != "modifier" || gesture != (Gesture{
			Type: clipboardcopy.Gesture, FieldPattern: gesture.FieldPattern,
			LinePattern: gesture.LinePattern, SectionDelimiter: gesture.SectionDelimiter,
		}) {
			return errors.New("invalid copy-fields gesture")
		}
		if _, err := clipboardcopy.Compile(manifest.Gesture.FieldPattern); err != nil {
			return err
		}
		if _, err := clipboardcopy.CompileSections(gesture.LinePattern, gesture.SectionDelimiter); err != nil {
			return err
		}
		for name, b := range manifest.Bindings {
			if (name != "CTRL" && name != "WIN_AS_CTRL") || b.Key != "Key_C" {
				return errors.New("invalid copy-fields binding")
			}
		}
	case "press":
		if manifest.Gesture.HoldMS == 0 || manifest.Gesture.HoldMS > 1000 {
			return errors.New("press input Action gesture holdMs must be between 1 and 1000")
		}
		if manifest.Gesture.LeaseMS != 0 || manifest.Gesture.OperationField != "" || manifest.Gesture.LeaseIDField != "" {
			return errors.New("press input Action gesture must not declare lease fields")
		}
		if manifest.Gesture.HoldMSInputField == "" {
			if manifest.Gesture.MinHoldMS != 0 || manifest.Gesture.MaxHoldMS != 0 {
				return errors.New("input Action gesture hold bounds require holdMsInputField")
			}
		} else {
			if strings.TrimSpace(manifest.Gesture.HoldMSInputField) != manifest.Gesture.HoldMSInputField {
				return errors.New("input Action gesture holdMsInputField must be canonical")
			}
			if manifest.Gesture.MinHoldMS == 0 || manifest.Gesture.MaxHoldMS < manifest.Gesture.MinHoldMS || manifest.Gesture.MaxHoldMS > 1000 {
				return errors.New("input Action dynamic hold bounds must be from 1 through 1000")
			}
			if manifest.Gesture.HoldMS < manifest.Gesture.MinHoldMS || manifest.Gesture.HoldMS > manifest.Gesture.MaxHoldMS {
				return errors.New("input Action default holdMs must be within dynamic hold bounds")
			}
		}
	case "lease":
		if manifest.Gesture.HoldMS != 0 || manifest.Gesture.HoldMSInputField != "" || manifest.Gesture.MinHoldMS != 0 || manifest.Gesture.MaxHoldMS != 0 {
			return errors.New("lease input Action gesture must not declare press hold fields")
		}
		if manifest.Gesture.LeaseMS < 1000 || manifest.Gesture.LeaseMS > 10000 {
			return errors.New("lease input Action gesture leaseMs must be from 1000 through 10000")
		}
		if strings.TrimSpace(manifest.Gesture.OperationField) == "" || strings.TrimSpace(manifest.Gesture.OperationField) != manifest.Gesture.OperationField ||
			strings.TrimSpace(manifest.Gesture.LeaseIDField) == "" || strings.TrimSpace(manifest.Gesture.LeaseIDField) != manifest.Gesture.LeaseIDField ||
			manifest.Gesture.OperationField == manifest.Gesture.LeaseIDField {
			return errors.New("lease input Action gesture requires distinct canonical operationField and leaseIdField")
		}
	default:
		return fmt.Errorf("input Action gesture type %q is unsupported", manifest.Gesture.Type)
	}
	if constant {
		if _, ok := manifest.Bindings[manifest.Selector.Constant]; !ok {
			return errors.New("input Action selector constant does not name a binding")
		}
	}
	for name, binding := range manifest.Bindings {
		if name == "" || strings.TrimSpace(name) != name {
			return fmt.Errorf("input Action binding %q is not canonical", name)
		}
		control := binding.Control != ""
		controls := len(binding.Controls) != 0
		key := binding.Key != ""
		if boolCount(control, controls, key) != 1 {
			return fmt.Errorf("input Action binding %q must declare exactly one of control, controls, or key", name)
		}
		if control && (manifest.BindingSource.Type == BindingSourceLiteral || strings.TrimSpace(binding.Control) != binding.Control) {
			return fmt.Errorf("input Action binding %q has an invalid logical control", name)
		}
		if key {
			if manifest.BindingSource.Type != BindingSourceLiteral || strings.TrimSpace(binding.Key) != binding.Key {
				return fmt.Errorf("input Action binding %q has an invalid literal key", name)
			}
			if _, err := windowsinput.VirtualKey(binding.Key); err != nil {
				return fmt.Errorf("input Action binding %q: %w", name, err)
			}
		}
		if controls {
			if manifest.Gesture.Type != "lease" || manifest.BindingSource.Type == BindingSourceLiteral || len(binding.Controls) != 2 {
				return fmt.Errorf("input Action binding %q controls requires exactly two logical controls on a lease gesture", name)
			}
			seen := map[string]struct{}{}
			for _, candidate := range binding.Controls {
				if strings.TrimSpace(candidate) == "" || strings.TrimSpace(candidate) != candidate {
					return fmt.Errorf("input Action binding %q has an invalid logical control", name)
				}
				if _, ok := seen[candidate]; ok {
					return fmt.Errorf("input Action binding %q repeats logical control %q", name, candidate)
				}
				seen[candidate] = struct{}{}
			}
		}
	}
	if manifest.Files == nil || len(manifest.Files) != len(required) {
		return errors.New("input Action files must match the required members")
	}
	return nil
}

func boolCount(values ...bool) int {
	count := 0
	for _, value := range values {
		if value {
			count++
		}
	}
	return count
}

func validateMembers(root string, declared []string) error {
	want := append([]string(nil), declared...)
	sort.Strings(want)
	for index, name := range want {
		if name == "" || filepath.IsAbs(name) || filepath.ToSlash(filepath.Clean(name)) != name || strings.Contains(name, "..") {
			return fmt.Errorf("input Action member %q is not canonical", name)
		}
		if index != 0 && name == want[index-1] {
			return fmt.Errorf("input Action member %q is declared more than once", name)
		}
	}
	var found []string
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(root, name)
		if err != nil || relative == "." {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("input Action symlink is forbidden: %s", relative)
		}
		if entry.IsDir() {
			return nil
		}
		if filepath.ToSlash(relative) == ManifestName {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("input Action member is not regular: %s", relative)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Size() > maxFileBytes {
			return fmt.Errorf("input Action member is too large: %s", relative)
		}
		found = append(found, filepath.ToSlash(relative))
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(found)
	if strings.Join(found, "\n") != strings.Join(want, "\n") {
		return fmt.Errorf("input Action package members do not match manifest: found=%v declared=%v", found, want)
	}
	return nil
}

func readMember(name string) ([]byte, error) {
	info, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxFileBytes {
		return nil, errors.New("input Action member must be one bounded regular file")
	}
	return os.ReadFile(name)
}

func compileSchema(name string, data []byte) (*jsonschema.Schema, error) {
	if err := strictjson.Validate(data); err != nil {
		return nil, err
	}
	document, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.UseLoader(denyingLoader{})
	url := "https://windowsagent.invalid/input-action/" + name
	if err := compiler.AddResource(url, document); err != nil {
		return nil, err
	}
	return compiler.Compile(url)
}

type denyingLoader struct{}

func (denyingLoader) Load(string) (any, error) {
	return nil, errors.New("external schema resources are forbidden")
}

func decodeStrict(data []byte, target any) error {
	if err := strictjson.Validate(data); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}
