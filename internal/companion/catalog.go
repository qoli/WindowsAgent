// Package companion serves registered Agent Skill files over direct HTTP.
package companion

import (
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/skillpackage"
)

type Rule struct {
	ID     string               `json:"id"`
	Skills []skillpackage.Entry `json:"skills"`
}

type Catalog struct {
	Rules []Rule `json:"rules"`
}

// Discover also runs offline against a reviewed release tree, so the Harness
// can verify individual downloads without trusting a remote digest.
func Discover(store *rules.Store) (Catalog, error) {
	ids, err := store.RuleIDs()
	if err != nil {
		return Catalog{}, err
	}
	catalog := Catalog{Rules: []Rule{}}
	for _, id := range ids {
		skills, err := store.ReadSkills(id)
		if err != nil {
			return Catalog{}, err
		}
		if len(skills) > 0 {
			catalog.Rules = append(catalog.Rules, Rule{ID: id, Skills: skills})
		}
	}
	return catalog, nil
}
