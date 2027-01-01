package main

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"reflect"
	"slices"

	"strings"

	"github.com/qoli/WindowsAgent/internal/strictjson"
)

// Optional numbers and token maps use JSON on both surfaces. Preserve 0 and
// replace an entire map when overriding a file (never merge token biases).
type jsonOption struct{ dst any }

type boolOption struct{ jsonOption }

func (boolOption) IsBoolFlag() bool { return true }

func (o jsonOption) String() string {
	b, _ := json.Marshal(o.dst)
	if string(b) == "null" {
		return ""
	}
	return string(b)
}

func (o jsonOption) Set(raw string) error {
	invalid := errors.New("expected a JSON boolean, number or token bias map")
	if len(raw) > 1<<20 || strictjson.Validate([]byte(raw)) != nil {
		return invalid
	}
	dst := reflect.ValueOf(o.dst).Elem()
	next := reflect.New(dst.Type())
	if json.Unmarshal([]byte(raw), next.Interface()) != nil || next.Elem().IsNil() {
		return invalid
	}
	if next.Elem().Kind() == reflect.Map {
		var got, want map[string]any
		b, _ := json.Marshal(next.Interface())
		if next.Elem().Len() == 0 || json.Unmarshal([]byte(raw), &got) != nil || json.Unmarshal(b, &want) != nil || !reflect.DeepEqual(got, want) {
			return invalid
		}
	}
	dst.Set(next.Elem())
	return nil
}

type parameter struct {
	Field string   `json:"field"`
	Flag  string   `json:"flag"`
	APIs  []string `json:"apis"`
	Usage string   `json:"usage"`
}

// One registration supplies CLI parsing, overrides and the discoverable
// catalogue. Model-specific support is checked by the selected provider.
func (c *inferenceConfig) flags(fs *flag.FlagSet) []parameter {
	local := []string{"qwen4"}
	all := local
	c.API = "qwen4"
	c.Width, c.Height = 960, 544
	var params []parameter
	add := func(apis []string, name string, dst any, usage string) {
		switch p := dst.(type) {
		case **bool:
			fs.Var(boolOption{jsonOption{dst}}, name, usage)
		case *string:
			fs.StringVar(p, name, *p, usage)
		case *int:
			fs.IntVar(p, name, *p, usage)
		default:
			fs.Var(jsonOption{dst}, name, usage)
		}
		parts := strings.Split(name, "-")
		for i := 1; i < len(parts); i++ {
			parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
		}
		params = append(params, parameter{strings.Join(parts, ""), "--" + name, apis, usage})
	}
	add(all, "api", &c.API, "qwen4 (default)")
	add(all, "model", &c.Model, "required checkpoint directory")
	add(all, "width", &c.Width, "image width (default 960, multiple of 32 for Qwen4)")
	add(all, "height", &c.Height, "image height (default 544, multiple of 32 for Qwen4)")
	add(local, "custom-vision", &c.CustomVision, "launch custom MLX vision instead of the Strata profile encoder (default false)")
	add(local, "vision", &c.Vision, "absolute qwen4-vision executable used only with --custom-vision")
	add(local, "strata-profile", &c.StrataProfile, "required absolute private Strata Metal profile")
	return params
}

func listConfig(w io.Writer, params []parameter, api string) error {
	var out []parameter
	for _, p := range params {
		if api == "" || slices.Contains(p.APIs, api) {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return errors.New("unknown inference API")
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(out)
}
