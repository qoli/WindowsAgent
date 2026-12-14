package ruleworkspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalOnly(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Example.exe")
	folder := filepath.Join(dir, "Skills", "analyse")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	guide := filepath.Join(dir, "AGENTS.md")
	skill := filepath.Join(folder, "SKILL.md")
	good := "---\nname: analyse\ndescription: Check an export.\n---\nInspect."
	write(skill, good)
	write(guide, "[offline](Skills/analyse/SKILL.md)")
	if w, err := Open(root, "EXAMPLE.exe"); err != nil || len(w.Skills) != 1 || w.ID != "Example.exe" {
		t.Fatalf("%+v %v", w, err)
	}
	for _, bad := range []string{"../Example.exe", "x\\Example.exe", "Example", "."} {
		if _, err := Open(root, bad); err == nil {
			t.Fatal(bad)
		}
	}
	for _, bad := range []string{"", "---", "name: bad", strings.Replace(good, "analyse", "other", 1)} {
		write(skill, bad)
		if _, err := Open(root, "Example.exe"); err == nil {
			t.Fatal(bad)
		}
	}
	write(skill, good)
	for _, bad := range []string{"Skills/missing/SKILL.md", "../Skills/analyse/SKILL.md", "Skills/../secret", "Skills/Analyse/SKILL.md"} {
		write(guide, "[x]("+bad+")")
		if _, err := Open(root, "Example.exe"); err == nil {
			t.Fatal(bad)
		}
	}
}
func TestRepository(t *testing.T) {
	root := filepath.Join("..", "..", "Rules")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			if _, err := Open(root, e.Name()); err != nil {
				t.Error(err)
			}
		}
	}
}
