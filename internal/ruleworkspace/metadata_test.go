package ruleworkspace

import (
	"strings"
	"testing"
)

const guide = "---\nname: research\ndescription: >-\n  Analyze a\n  local report.\nmetadata:\n  version: '1'\n---\nUse the attached report.\n"

func TestRejectMalformedMetadata(t *testing.T) {
	for _, text := range []string{
		"", "no frontmatter", "---\nname: research\n---\nx",
		"---\nname: research\ndescription: hi\n---\n ",
		strings.Replace(guide, "research", "other", 1),
		strings.Replace(guide, "metadata:", "name: research\nmetadata:", 1),
		strings.Replace(guide, "local report.", strings.Repeat("文", 1025), 1),
		"---\nname: research\ndescription: 123\n---\nx",
		"---\nname: research\ndescription: [a,b]\n---\nx",
	} {
		if _, err := Description([]byte(text), "research"); err == nil {
			t.Error("invalid frontmatter accepted")
		}
	}
	for _, name := range []string{"", "no--dash", "bad-", "-bad", "Bad", "poe.profile", "../escape", `a\b`, "aux", strings.Repeat("a", 65)} {
		if ValidName(name) {
			t.Errorf("accepted name %q", name)
		}
	}
}
