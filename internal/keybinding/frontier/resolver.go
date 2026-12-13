// Package frontier resolves the active keyboard preset for the Elite Dangerous
// Rule. The host supplies a directory. Actions supply only logical controls.
package frontier

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/qoli/WindowsAgent/internal/keybinding"
)

const (
	Source       = "frontier-active-preset-v1"
	RuleID       = "EliteDangerous64.exe"
	selector     = "StartPreset.4.start"
	maxFileBytes = 1 << 20
)

type Options struct {
	root        string
	defaultRoot string
}

func (o *Options) RegisterFlags(fs *flag.FlagSet, localAppData string) {
	o.defaultRoot = filepath.Join(localAppData, "Frontier Developments", "Elite Dangerous", "Options", "Bindings")
	fs.StringVar(&o.root, "frontier-bindings-root", "", "absolute Elite Dangerous bindings directory; empty uses LOCALAPPDATA/Frontier Developments/Elite Dangerous/Options/Bindings")
}

func (o Options) Resolver() (keybinding.Resolver, error) {
	if o.root == "" {
		o.root = o.defaultRoot
	}
	return New(o.root)
}

// An unconfigured resolver can validate the declaration offline. It cannot
// consult a preset until the host supplies an absolute root.
func New(root string) (keybinding.Resolver, error) {
	if root != "" && !filepath.IsAbs(root) {
		return keybinding.Resolver{}, errors.New("--frontier-bindings-root must be empty or an absolute path")
	}
	return keybinding.Resolver{ID: Source, RuleID: RuleID, Resolve: directory(root).resolve}, nil
}

type directory string

func (d directory) resolve(ctx context.Context, controls []string) (keybinding.Match, error) {
	if d == "" {
		return keybinding.Match{}, errors.New("Frontier binding source is not configured")
	}
	root := string(d)
	info, err := os.Lstat(root)
	if err != nil {
		return keybinding.Match{}, fmt.Errorf("stat Frontier bindings directory: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return keybinding.Match{}, errors.New("Frontier bindings root must be a non-symlink directory")
	}
	data, err := readFile(filepath.Join(root, selector))
	if err != nil {
		return keybinding.Match{}, fmt.Errorf("read active Elite Dangerous preset: %w", err)
	}
	first, _, _ := strings.Cut(string(data), "\n")
	active := strings.TrimSuffix(first, "\r")
	if active == "" || strings.TrimSpace(active) != active {
		return keybinding.Match{}, errors.New("active Elite Dangerous preset is empty or non-canonical")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return keybinding.Match{}, fmt.Errorf("list Elite Dangerous binding files: %w", err)
	}
	var selected *xml.Decoder
	var filename string
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return keybinding.Match{}, err
		}
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".binds") {
			continue
		}
		data, err := readFile(filepath.Join(root, entry.Name()))
		if err != nil {
			return keybinding.Match{}, fmt.Errorf("read Elite Dangerous binding file %s: %w", entry.Name(), err)
		}
		decoder := xml.NewDecoder(bytes.NewReader(data))
		name, err := presetName(decoder)
		if err != nil {
			return keybinding.Match{}, fmt.Errorf("inspect Elite Dangerous binding file %s: %w", entry.Name(), err)
		}
		if name != active {
			continue
		}
		if selected != nil {
			return keybinding.Match{}, fmt.Errorf("multiple .binds files declare active Elite Dangerous preset %q", active)
		}
		// Keep the decoder positioned just after Root. Identity and all
		// controls must come from exactly the same bounded byte slice.
		selected, filename = decoder, entry.Name()
	}
	if selected == nil {
		return keybinding.Match{}, fmt.Errorf("no .binds file declares active Elite Dangerous preset %q", active)
	}
	keys, err := readControls(ctx, selected, controls)
	if err != nil {
		return keybinding.Match{}, err
	}
	return keybinding.Match{Keys: keys, Evidence: map[string]string{"activePreset": active, "bindingFile": filename}}, nil
}

func readFile(name string) ([]byte, error) {
	st, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxFileBytes {
		return nil, errors.New("preset file must be a regular non-symlink file at most 1 MiB")
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(st, opened) || !opened.Mode().IsRegular() {
		return nil, errors.New("preset file changed during open")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileBytes || int64(len(data)) != st.Size() {
		return nil, errors.New("preset file size changed during read")
	}
	return data, nil
}

func presetName(decoder *xml.Decoder) (string, error) {
	for {
		token, err := decoder.Token()
		if err != nil {
			return "", err
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		if start.Name.Local != "Root" {
			return "", errors.New("first XML element is not Root")
		}
		for _, attribute := range start.Attr {
			if attribute.Name.Local == "PresetName" && attribute.Value != "" {
				return attribute.Value, nil
			}
		}
		return "", errors.New("Root is missing PresetName")
	}
}

type endpoint struct {
	Device string `xml:"Device,attr"`
	Key    string `xml:"Key,attr"`
}

func readControls(ctx context.Context, decoder *xml.Decoder, controls []string) ([]string, error) {
	keys := make([]string, len(controls))
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("decode Elite Dangerous binding file: %w", err)
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		for i, control := range controls {
			if start.Name.Local != control {
				continue
			}
			if keys[i] != "" {
				return nil, fmt.Errorf("Elite Dangerous preset repeats control %s", control)
			}
			var pair struct{ Primary, Secondary endpoint }
			if err := decoder.DecodeElement(&pair, &start); err != nil {
				return nil, fmt.Errorf("decode Elite Dangerous control %s: %w", control, err)
			}
			for _, e := range []endpoint{pair.Primary, pair.Secondary} {
				if e.Device != "Keyboard" || e.Key == "" {
					continue
				}
				if keys[i] != "" && keys[i] != e.Key {
					return nil, fmt.Errorf("Elite Dangerous control %s has ambiguous Keyboard bindings", control)
				}
				keys[i] = e.Key
			}
			if keys[i] == "" {
				return nil, fmt.Errorf("Elite Dangerous control %s has no Keyboard binding", control)
			}
			break
		}
	}
	for i, key := range keys {
		if key == "" {
			return nil, fmt.Errorf("Elite Dangerous control %s is missing from active preset", controls[i])
		}
	}
	return keys, nil
}
