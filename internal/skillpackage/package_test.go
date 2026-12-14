package skillpackage

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const guide = "---\nname: research\ndescription: >-\n  Analyze a\n  local report.\nmetadata:\n  version: '1'\n---\nUse the attached report.\n"

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPortableSnapshot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Game Example.exe")
	root := filepath.Join(dir, "Skills", "research")
	put(t, filepath.Join(root, "SKILL.md"), strings.ReplaceAll(guide, "\n", "\r\n"))
	script := filepath.Join(root, "scripts", "read.py")
	put(t, script, "# helper\n")
	entry, data, err := Load(dir, "research", true)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Description != "Analyze a local report." || entry.Entry != "/v1/skills/Game%20Example.exe/research/SKILL.md" ||
		entry.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) || entry.Validate("Game Example.exe") != nil {
		t.Fatalf("entry %+v", entry)
	}
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(r.File) != 2 || r.File[0].Name != "research/SKILL.md" || r.File[1].Name != "research/scripts/read.py" {
		t.Fatalf("archive error %v", err)
	}
	tm := time.Unix(1000, 0)
	if err := os.Chtimes(script, tm, tm); err != nil {
		t.Fatal(err)
	}
	next, empty, err := Load(dir, "research", false)
	if err != nil || next != entry || empty != nil {
		t.Fatalf("unstable metadata %+v %v", next, err)
	}
	put(t, script, "# edited\n")
	if err := os.Chtimes(script, tm, tm); err != nil {
		t.Fatal(err)
	}
	next, _, err = Load(dir, "research", false)
	if err != nil || next.SHA256 == entry.SHA256 {
		t.Fatalf("script edit ignored: %v", err)
	}
}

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
		if _, err := description([]byte(text), "research"); err == nil {
			t.Error("invalid frontmatter accepted")
		}
	}
	for _, name := range []string{"", "no--dash", "bad-", "-bad", "Bad", "poe.profile", "../escape", `a\b`, "aux", strings.Repeat("a", 65)} {
		if ValidName(name) {
			t.Errorf("accepted name %q", name)
		}
	}
}

func TestRejectUnsafeFiles(t *testing.T) {
	for _, kind := range []string{"hidden", "hardlink", "dir-link", "file-link", "oversize", "count", "missing", "case-collision"} {
		t.Run(kind, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "Game.exe")
			root := filepath.Join(dir, "Skills", "research")
			if kind != "missing" {
				put(t, filepath.Join(root, "SKILL.md"), guide)
			}
			outside := filepath.Join(dir, "private.txt")
			put(t, outside, "private")
			bad := filepath.Join(root, "extra")
			switch kind {
			case "hidden":
				put(t, filepath.Join(root, "scripts", ".env"), "private")
			case "hardlink":
				if err := os.Link(outside, bad); err != nil {
					t.Skip(err)
				}
			case "dir-link", "file-link":
				if kind == "dir-link" {
					outside = dir
				}
				if err := os.Symlink(outside, bad); err != nil {
					t.Skip(err)
				}
			case "oversize":
				put(t, bad, "")
				if err := os.Truncate(bad, maxBytes+1); err != nil {
					t.Fatal(err)
				}
			case "count":
				for i := 0; i < maxEntries; i++ {
					put(t, fmt.Sprintf("%s%d", bad, i), "")
				}
			case "missing":
				put(t, bad, "no guide")
			case "case-collision":
				put(t, bad, "first")
				other := filepath.Join(root, "EXTRA")
				if _, err := os.Stat(other); err == nil {
					t.Skip("case-insensitive filesystem")
				}
				put(t, other, "second")
			}
			if _, data, err := Load(dir, "research", true); err == nil || data != nil {
				t.Fatal("unsafe package published")
			}
		})
	}
}
