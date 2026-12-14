package artifact

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/rules"
)

// Historical navigation is accepted only when reading committed metadata.
// Returning Resolution alone prevents dead endpoints from being advertised.
type historicalResolution struct {
	rules.Resolution
	Agents *rules.Document `json:"agents,omitempty"`
	Skills []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Entry       string `json:"entry"`
		Download    string `json:"download"`
		SHA256      string `json:"sha256"`
	} `json:"skills,omitempty"`
}

var legacyName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
var legacyReserved = regexp.MustCompile(`^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)
var legacyDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (r historicalResolution) validateLegacy() error {
	if r.Agents == nil && r.Skills == nil {
		return nil
	}
	id := url.PathEscape(r.ID)
	if r.Generation != "" || r.SchemaVersion != 0 || r.Status != rules.StatusMatched || r.Agents == nil || r.Agents.URL != "/v1/rules/"+id+"/AGENTS.md" || r.Agents.ContentType != "text/markdown; charset=utf-8" || len(r.Skills) > 32 {
		return errors.New("invalid historical guide")
	}
	seen := map[string]bool{}
	for _, s := range r.Skills {
		base := "/v1/skills/" + id + "/" + s.Name
		if !legacyName.MatchString(s.Name) || legacyReserved.MatchString(s.Name) || len(s.Name) > 64 || seen[s.Name] || s.Description == "" || strings.TrimSpace(s.Description) != s.Description || utf8.RuneCountInString(s.Description) > 1024 || s.Entry != base+"/SKILL.md" || s.Download != base+".zip" || !legacyDigest.MatchString(s.SHA256) {
			return errors.New("invalid historical Skill")
		}
		seen[s.Name] = true
	}
	return nil
}
