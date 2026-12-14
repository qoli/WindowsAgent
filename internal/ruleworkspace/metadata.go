package ruleworkspace

import (
	"errors"
	"go.yaml.in/yaml/v3"
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxGuide = 1 << 20

var (
	namePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	reserved    = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9¹²³]|lpt[0-9¹²³])(\.|$)`)
)

func ValidName(name string) bool {
	return len(name) <= 64 && namePattern.MatchString(name) && !reserved.MatchString(name)
}

func validDescription(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && utf8.RuneCountInString(s) <= 1024
}

func Description(guide []byte, name string) (string, error) {
	if len(guide) > maxGuide || !utf8.Valid(guide) {
		return "", errors.New("invalid or oversized SKILL.md")
	}
	text := strings.ReplaceAll(string(guide), "\r\n", "\n")
	header, body, ok := strings.Cut(strings.TrimPrefix(text, "---\n"), "\n---\n")
	if !ok || !strings.HasPrefix(text, "---\n") || strings.TrimSpace(body) == "" || len(header) > 32<<10 {
		return "", errors.New("SKILL.md requires frontmatter and instructions")
	}
	var fields map[string]yaml.Node
	if err := yaml.Unmarshal([]byte(header), &fields); err != nil {
		return "", errors.New("invalid SKILL.md frontmatter")
	}
	n, d := fields["name"], fields["description"]
	desc := strings.TrimSpace(d.Value)
	if n.Kind != yaml.ScalarNode || n.Tag != "!!str" || n.Value != name || d.Kind != yaml.ScalarNode || d.Tag != "!!str" || !validDescription(desc) {
		return "", errors.New("SKILL.md requires a matching name and a valid description")
	}
	return desc, nil
}
