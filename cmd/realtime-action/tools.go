package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qoli/WindowsAgent/internal/realtime"
	"github.com/qoli/WindowsAgent/internal/strictjson"
)

type resolver struct {
	schema
	path   string
	files  map[string]layer
	plans  map[string]realtime.InferencePlan
	report *resolution
}

// The flag set also contains launcher and device options. Only explicitly
// visited catalogue fields participate in the inference merge.
func (s schema) commandLine(fs *flag.FlagSet) (document, error) {
	raw := make(map[string]json.RawMessage)
	visited := map[string]*flag.Flag{}
	fs.Visit(func(f *flag.Flag) { visited["--"+f.Name] = f })
	for name, p := range s {
		if f := visited[p.Flag]; f != nil {
			value := f.Value.String()
			if name == "tools" && (len(value) > 1<<20 || strictjson.Validate([]byte(value)) != nil) {
				return document{}, errors.New("cli.tools: expected valid JSON without duplicate keys, at most 1 MiB")
			}
			if p.Type == "string" {
				raw[name], _ = json.Marshal(value)
			} else {
				raw[name] = json.RawMessage(value)
			}
		}
	}
	d, err := s.parse(raw, "cli")
	if err != nil {
		return d, err
	}
	if f := visited["--unset"]; f != nil {
		for _, name := range strings.Split(f.Value.String(), ",") {
			k := strings.TrimSpace(name)
			if !s[k].resettable() || d.base[k].raw != nil {
				return d, fmt.Errorf("--unset: unknown, protected or explicitly set field %q", k)
			}
			d.base[k] = setting{raw: json.RawMessage("null"), source: "cli.unset"}
		}
	}
	return d, nil
}

func (r *resolver) readProfile(ref setting) (layer, error) {
	var name string
	_ = json.Unmarshal(ref.raw, &name)
	if !filepath.IsAbs(name) {
		if r.path == "" {
			return nil, fmt.Errorf("%s: relative profile needs --config", ref.source)
		}
		name = filepath.Join(filepath.Dir(r.path), name)
	}
	name = filepath.Clean(name)
	if cached, ok := r.files[name]; ok {
		return cached, nil
	}
	doc, err := r.read(name, "profile", true)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ref.source, err)
	}
	if doc.base.text("api") == "" || doc.base.text("model") == "" {
		return nil, fmt.Errorf("%s: referenced profile requires api and model", ref.source)
	}
	if err := r.migrate(doc.base, doc.base.text("api"), ref.source); err != nil {
		return nil, err
	}
	if r.report.Full {
		if _, err := r.inspect(doc.base, ""); err != nil {
			return nil, fmt.Errorf("%s: %w", ref.source, err)
		}
	}
	r.files[name] = doc.base
	return doc.base, nil
}

func (r *resolver) migrate(l layer, api, source string) error {
	for _, k := range []string{"customVision", "vision"} {
		if field, ok := l[k]; ok {
			if api != "qwen4" {
				return fmt.Errorf("%s: retired field is invalid for a remote model", field.source)
			}
			warning := source + "." + k + ": ignored inactive legacy option, remove it from the launcher profile. Vision belongs to the upstream model."
			if !slices.Contains(r.report.Warnings, warning) {
				r.report.Warnings = append(r.report.Warnings, warning)
			}
			delete(l, k)
		}
	}
	return nil
}

func (r *resolver) stage(stage realtime.Stage, root layer, file, cli layer) (layer, error) {
	// Choosing a new profile replaces the whole stage's previous binding.
	ref := file["profile"]
	if cli["profile"].raw != nil {
		file = nil
		ref = cli["profile"]
	}
	base := root
	if ref.raw != nil {
		var err error
		base, err = r.readProfile(ref)
		if err != nil {
			return nil, err
		}
		base = maps.Clone(base)
		for k, v := range base {
			v.source = ref.source + strings.TrimPrefix(v.source, "profile")
			base[k] = v
		}
	}
	// Apply both patches in order, so a CLI endpoint/model switch can
	// revoke bindings inherited from the file as well as from the root.
	out := base
	for _, p := range []layer{file, cli} {
		if p == nil {
			continue
		}
		out = out.merge(p)
		delete(out, "profile")
		if err := r.migrate(out, out.text("api"), "tools."+string(stage)); err != nil {
			return nil, err
		}
	}
	if stage == realtime.Stability && out.text("api") == "qwen4" {
		out = maps.Clone(out)
		for key, value := range map[string]string{"width": "512", "height": "288"} {
			explicit := file[key].raw != nil || cli[key].raw != nil
			_, inProfile := base[key]
			if (!explicit && (ref.raw == nil || !inProfile)) || string(out[key].raw) == "null" {
				v := setting{raw: json.RawMessage(value), source: "stability.default"}
				if string(out[key].raw) == "null" {
					v.resetBy = out[key].source
				}
				out[key] = v
			}
		}
	}
	return out, nil
}

func (r *resolver) inspect(l layer, stage realtime.Stage) (realtime.InferencePlan, error) {
	c, err := l.decode()
	if err != nil {
		return nil, err
	}
	// Include private endpoint and credential references in the in-memory
	// equality test. Public fingerprints deliberately omit them.
	b, err := json.Marshal(c)
	if err != nil {
		return nil, errors.New("invalid inference settings")
	}
	key := string(b)
	if stage == realtime.Stability && c.API == "qwen4" {
		key += ":window"
	}
	if plan := r.plans[key]; plan != nil {
		return plan, nil
	}
	p, err := c.inspect(stage != realtime.Stability)
	if err != nil {
		if slices.Contains(r.schema["api"].APIs, c.API) {
			var conflicts []string
			for k, v := range l {
				if string(v.raw) != "null" && !slices.Contains(r.schema[k].APIs, c.API) {
					conflicts = append(conflicts, v.source)
				}
			}
			if len(conflicts) > 0 {
				slices.Sort(conflicts)
				return nil, fmt.Errorf("%s unsupported by %s: %w", strings.Join(conflicts, ", "), c.API, err)
			}
		}
		return nil, err
	}
	r.plans[key] = p
	return p, nil
}

func resolveInference(fs *flag.FlagSet, path string, params []parameter, reuse, full bool) (*resolution, error) {
	return resolveActive(fs, path, params, reuse, full, true)
}
func resolveActive(fs *flag.FlagSet, path string, params []parameter, reuse, full, vlm bool) (*resolution, error) {
	result := &resolution{Mode: realtime.Staged, Fields: make(map[string]map[string]fieldInfo), Full: full}
	r := resolver{schema: make(schema), path: path, files: make(map[string]layer), plans: make(map[string]realtime.InferencePlan), report: result}
	for _, p := range params {
		r.schema[p.Field] = p
	}
	file := document{base: layer{"api": {raw: json.RawMessage(`"qwen4"`), source: "default"}}}
	var err error
	if path != "" {
		file, err = r.read(path, "config", false)
		if err != nil {
			return result, err
		}
		if err = r.migrate(file.base, file.base.text("api"), "config"); err != nil {
			return result, err
		}
	}
	cli, err := r.commandLine(fs)
	if err != nil {
		return result, err
	}
	if file.mode != "" {
		result.Mode = file.mode
	}
	if cli.mode != "" {
		result.Mode = cli.mode
	}
	result.Active = result.Mode.Stages(vlm)
	replace := fs.Lookup("replace-tools").Value.String() == "true"
	root := file.base.merge(cli.base)
	plans := make(map[realtime.Stage]realtime.InferencePlan)
	var failures []error
	reject := func(name string, err error) {
		if result.Rejected == nil {
			result.Rejected = make(map[string]string)
		}
		result.Rejected[name] = err.Error()
		failures = append(failures, fmt.Errorf("%s: %w", name, err))
	}
	check := func(name string, stage realtime.Stage, fields layer) realtime.InferencePlan {
		p, err := r.inspect(fields, stage)
		result.Fields[name] = describe(fields, p)
		if err != nil {
			reject(name, err)
		}
		return p
	}
	if full {
		if (root["api"].source != "" && root["api"].source != "default") || root["model"].raw != nil {
			check("base", "", root)
		}
		if path != "" && len(cli.base) != 0 && (file.base["api"].raw != nil || file.base["model"].raw != nil) {
			check("config.base", "", file.base)
		}
	}
	stages := result.Active
	if full {
		// Validate dormant patches too, without inventing bindings for
		// absent tools or starting inactive workers.
		stages = slices.Clone(stages)
		for _, stage := range realtime.KnownTools() {
			if !slices.Contains(stages, stage) && (file.tools[stage] != nil || cli.tools[stage] != nil) {
				stages = append(stages, stage)
			}
		}
	}
	for _, stage := range stages {
		name := "tools." + string(stage)
		stored, override := file.tools[stage], cli.tools[stage]
		if full && stored != nil && (replace || len(cli.base) > 0 || override != nil) {
			fields, err := r.stage(stage, file.base, stored, nil)
			if err != nil {
				reject("config."+name, err)
			} else {
				check("config."+name, stage, fields)
			}
		}
		if replace {
			stored = nil
		} else if stored != nil && stored["profile"].raw == nil && len(cli.base) > 0 {
			stored = maps.Clone(stored)
			stored.rebind(file.base.merge(stored), root.merge(stored))
		}
		fields, err := r.stage(stage, root, stored, override)
		if err != nil {
			reject(name, err)
			continue
		}
		p := check(name, stage, fields)
		if p != nil && slices.Contains(result.Active, stage) {
			plans[stage] = p
			if reuse && p.Identity().API != "qwen4" {
				reject(name, errors.New("--reuse-identical requires local qwen4 for every live tool"))
			}
		}
	}
	if err = errors.Join(failures...); err != nil {
		return result, err
	}
	result.plan, err = result.Mode.Plan(plans, vlm)
	return result, err
}
