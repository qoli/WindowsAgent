package companion

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
)

const (
	maxSkills      = 16
	maxBundleBytes = 1 << 20
)

var (
	identifier    = regexp.MustCompile(`^[a-z0-9]+([.-][a-z0-9]+)*$`)
	operationName = regexp.MustCompile(`^[a-z][a-z0-9-]+$`)
)

type catalogEntry struct {
	Metadata
	BundleSHA256 string `json:"bundleSha256,omitempty"`
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func validateSkill(skill Skill) error {
	if len(skill.ID) > 64 || len(skill.Version) > 64 || !identifier.MatchString(skill.ID) || !identifier.MatchString(skill.Version) {
		return fmt.Errorf("invalid Skill identity %q at %q", skill.ID, skill.Version)
	}
	if skill.RequiresForeground || len(skill.Effects) != 1 || skill.Effects[0] != "account.read" {
		return fmt.Errorf("unsupported effects for Skill %q", skill.ID)
	}
	if strings.TrimSpace(skill.Description) == "" || len(skill.Description) > 1024 || strings.TrimSpace(skill.Guide) == "" || len(skill.Operations) < 1 || len(skill.Operations) > 64 {
		return fmt.Errorf("incomplete or oversized Skill %q", skill.ID)
	}
	return nil
}

// New builds one immutable, version-exact route table. The explicitly named
// primary Skill owns the session-level account endpoints. Extra Skills never
// register account routes, even when operation names overlap.
func New(primary Skill, auth [32]byte, account map[string]Operation, additional ...Skill) (*Server, error) {
	if len(additional) >= maxSkills {
		return nil, fmt.Errorf("at most %d Skills can be served", maxSkills)
	}
	skills := append([]Skill{primary}, additional...)
	sort.Slice(skills, func(i, j int) bool { return skills[i].ID < skills[j].ID })
	s := &Server{auth: auth, routes: map[string]http.HandlerFunc{}}
	catalog := make([]catalogEntry, 0, len(skills))
	for i, skill := range skills {
		if err := validateSkill(skill); err != nil {
			return nil, err
		}
		if i > 0 && skills[i-1].ID == skill.ID {
			return nil, fmt.Errorf("duplicate Skill ID %q", skill.ID)
		}
		bundle, err := json.Marshal(skill)
		if err != nil {
			return nil, err
		}
		if len(bundle) > maxBundleBytes {
			return nil, fmt.Errorf("Skill %q exceeds bundle size limit", skill.ID)
		}
		base := "/v1/skills/" + skill.ID + "/versions/" + skill.Version
		s.routes["GET "+base] = document(bundle)
		if err := s.operations(base+"/operations/", skill.Metadata, skill.Operations); err != nil {
			return nil, err
		}
		entry := catalogEntry{Metadata: skill.Metadata}
		if len(skills) == 1 {
			// Preserve the single-bundle pairing and discovery format.
			s.Digest = digest(bundle)
		} else {
			entry.BundleSHA256 = digest(bundle)
		}
		catalog = append(catalog, entry)
	}
	if err := s.operations("/v1/account/", primary.Metadata, account); err != nil {
		return nil, err
	}
	doc := Object{"protocol": 1, "skills": catalog}
	if len(skills) > 1 {
		doc["accountSkill"] = primary.ID
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	if len(skills) > 1 {
		// The Harness pins these exact bytes from its own reviewed build.
		// Each independently fetched guide is pinned transitively.
		s.catalogPin = true
		s.Digest = digest(raw)
	}
	s.routes["GET /v1/skills"] = document(raw)
	return s, nil
}

func document(data []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) }
}

func (s *Server) readiness(address, pin string, reverse, resident bool) Object {
	doc := Object{"address": address, "reverse": reverse, "certificateSha256": pin}
	if resident {
		doc["resident"] = true
	}
	if s.catalogPin {
		doc["catalogSha256"] = s.Digest
	} else {
		doc["bundleSha256"] = s.Digest
	}
	return doc
}
