// Package ruleapp links reviewed local helpers to the lifetime of a foreground
// process with an installed Rule. No launch parameters come from the Rule.
package ruleapp

import (
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
	"github.com/qoli/WindowsAgent/internal/rules"
)

const configName = "rule-apps.json"

type asset struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

type binding struct {
	ID        string   `json:"id"`
	RuleID    string   `json:"ruleId"`
	Owner     string   `json:"owner"`
	Directory string   `json:"directory"` // one directory directly under LocalAppData
	Image     asset    `json:"image"`
	Helpers   []asset  `json:"helpers"`
	Args      []string `json:"args"`
}

type config struct {
	SchemaVersion int       `json:"schemaVersion"`
	Apps          []binding `json:"apps"`
}

var idPattern = regexp.MustCompile("^[a-z][a-z0-9-]{0,47}$")
var argPattern = regexp.MustCompile("^--[a-z][a-z0-9-]{0,63}$")

func component(name string) bool {
	return !strings.Contains(name, "/") && ruleinventory.ValidatePath(name) == nil
}

func (b binding) matches(name, path string) bool {
	return strings.EqualFold(name, b.RuleID) && strings.EqualFold(path, b.Owner)
}
func (b binding) digest() string {
	data, _ := json.Marshal(b)
	return ruleinventory.Hash(data)
}
func (b binding) images() []asset { return append([]asset{b.Image}, b.Helpers...) }

func validOwner(path, id string) bool {
	if len(path) < 4 || !((path[0] >= 'a' && path[0] <= 'z') || (path[0] >= 'A' && path[0] <= 'Z')) || path[1:3] != ":\\" || strings.Contains(path, "/") {
		return false
	}
	rel := strings.ReplaceAll(path[3:], "\\", "/")
	return rules.ValidID(id) && strings.EqualFold(rel[strings.LastIndexByte(rel, '/')+1:], id) && ruleinventory.ValidatePath(rel) == nil
}

var errConfig = errors.New("invalid local Rule app configuration")

func loadConfig(root string) (map[string]binding, error) {
	var c config
	if err := rulefs.ReadJSON(filepath.Join(root, configName), 64<<10, &c); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, errConfig
	}
	if c.SchemaVersion != 1 || c.Apps == nil || len(c.Apps) > 16 {
		return nil, errConfig
	}
	out := map[string]binding{}
	images := map[string]bool{}
	for _, b := range c.Apps {
		if !idPattern.MatchString(b.ID) || out[b.ID].ID != "" || !validOwner(b.Owner, b.RuleID) || !component(b.Directory) || b.Args == nil || len(b.Args) > 8 || b.Helpers == nil || len(b.Helpers) > 8 {
			return nil, errConfig
		}
		for _, arg := range b.Args {
			if !argPattern.MatchString(arg) {
				return nil, errConfig
			}
		}
		for _, a := range b.images() {
			name := strings.ToLower(a.Name)
			if !component(a.Name) || !strings.HasSuffix(name, ".exe") || len(name) <= 4 || !ruleinventory.ValidHash(a.SHA256) || images[name] || strings.EqualFold(b.RuleID, name) {
				return nil, errConfig
			}
			images[name] = true
		}
		out[b.ID] = b
	}
	// An app must never become a trigger for another association.
	for _, b := range out {
		if images[strings.ToLower(b.RuleID)] {
			return nil, errConfig
		}
	}
	return out, nil
}

// Restart suppression contains only process identity and a binding digest.
// PID reuse, another session or a revised approval cannot inherit this state.
type identity struct {
	PID     uint32 `json:"pid"`
	Created int64  `json:"created"`
	Session uint32 `json:"session"`
}
type suppression struct {
	Binding string   `json:"binding"`
	Owner   identity `json:"owner"`
}

func (s *slot) marker() suppression { return suppression{s.digest, s.owner.identity()} }
func (s *slot) path(root string) string {
	return filepath.Join(root, "rule-app-"+s.binding.ID+".state.json")
}
func (s *slot) suppressed(root string) (bool, error) {
	var m suppression
	err := rulefs.ReadJSON(s.path(root), 1024, &m)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil || !ruleinventory.ValidHash(m.Binding) || m.Owner.PID == 0 || m.Owner.Session == 0 || m.Owner.Created <= 0 {
		return false, errors.New("invalid app state")
	}
	return m == s.marker(), nil
}
