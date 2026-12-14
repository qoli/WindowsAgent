// Package ruleworkspace reads local Harness instructions. No Windows services
// or installation are needed for offline discovery.
package ruleworkspace

import (
	"errors"
	"fmt"
	"github.com/qoli/WindowsAgent/internal/skillpackage"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Entry       string `json:"entry"`
}
type Workspace struct {
	ID     string  `json:"ruleId"`
	Guide  string  `json:"guide"`
	Skills []Skill `json:"skills"`
}

func Resolve(root, id string) (string, error) {
	if !strings.HasSuffix(strings.ToLower(id), ".exe") || strings.ContainsAny(id, "/\\:") || !filepath.IsLocal(id) || len(id) <= 4 {
		return "", errors.New("expected a single executable name")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", err
	}
	var match string
	for _, e := range entries {
		if strings.EqualFold(e.Name(), id) {
			if match != "" || !e.IsDir() {
				return "", fmt.Errorf("ambiguous or invalid Rule %q", id)
			}
			match = e.Name()
		}
	}
	if match == "" {
		return "", fmt.Errorf("local Rule %q: %w", id, os.ErrNotExist)
	}
	return match, nil
}

var route = regexp.MustCompile(`\]\(([^)\n]+)\)`)

func Open(root, id string) (Workspace, error) {
	var w Workspace
	canonical, err := Resolve(root, id)
	if err != nil {
		return w, err
	}
	dir := filepath.Join(root, canonical)
	guide, err := regular(filepath.Join(dir, "AGENTS.md"))
	if err != nil {
		return w, err
	}
	if strings.TrimSpace(string(guide)) == "" {
		return w, errors.New("empty Rule guide")
	}
	w = Workspace{ID: canonical, Guide: "AGENTS.md", Skills: []Skill{}}
	skills := filepath.Join(dir, "Skills")
	entries, err := directories(skills)
	if err != nil {
		return w, err
	}
	found := map[string]bool{}
	for _, e := range entries {
		name := e.Name()
		if name == ".DS_Store" {
			continue
		}
		if !e.IsDir() || !skillpackage.ValidName(name) {
			return w, fmt.Errorf("invalid Skill folder %q", name)
		}
		path := "Skills/" + name + "/SKILL.md"
		data, err := regular(filepath.Join(dir, filepath.FromSlash(path)))
		if err != nil {
			return w, err
		}
		desc, err := skillpackage.Description(data, name)
		if err != nil {
			return w, fmt.Errorf("Skill %q: %w", name, err)
		}
		found[path] = true
		w.Skills = append(w.Skills, Skill{Name: name, Description: desc, Entry: path})
	}
	for _, m := range route.FindAllStringSubmatch(string(guide), -1) {
		p := strings.ToLower(m[1])
		if (strings.HasPrefix(p, "skills/") || strings.Contains(p, "skill.md")) && !found[m[1]] {
			return w, fmt.Errorf("invalid local Skill route %q", m[1])
		}
	}
	return w, nil
}

func directories(path string) ([]os.DirEntry, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("expected directory %q", path)
	}
	return os.ReadDir(path)
}
func regular(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, fmt.Errorf("invalid guide %q", path)
	}
	return os.ReadFile(path)
}
