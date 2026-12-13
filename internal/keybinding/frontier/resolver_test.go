package frontier

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fixture = `<Root PresetName="Custom">
  <Left><Primary Device="Keyboard" Key="Key_LeftArrow"/></Left>
  <Up><Primary Device="{NoDevice}"/><Secondary Device="Keyboard" Key="Key_Up"/></Up>
</Root>`

func seed(t *testing.T, dir, name, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestActivePresetIsSelectedByDeclarationAndReRead(t *testing.T) {
	root := t.TempDir()
	seed(t, root, selector, "Custom\r\nOther\r\n")
	seed(t, root, "Other.binds", `<Root PresetName="Other"/>`)
	seed(t, root, "Named.BINDS", fixture)
	r, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	read := func(want string) {
		t.Helper()
		m, err := r.Resolve(context.Background(), []string{"Up", "Left"})
		if err != nil || strings.Join(m.Keys, ",") != want+",Key_LeftArrow" || m.Evidence["activePreset"] != "Custom" || m.Evidence["bindingFile"] != "Named.BINDS" {
			t.Fatalf("resolution=%+v error=%v", m, err)
		}
	}
	read("Key_Up")
	seed(t, root, "Named.BINDS", strings.Replace(fixture, "Key_Up", "Key_F1", 1))
	read("Key_F1")
}

func TestPresetFilesMustBeBoundedAndUnambiguous(t *testing.T) {
	for _, tc := range []struct{ name, file, contents, want string }{
		{"ambiguous", "duplicate.binds", fixture, "multiple .binds"},
		{"repeated control", "Custom.binds", strings.Replace(fixture, "</Root>", "<Up/></Root>", 1), "repeats control"},
		{"malformed", "Custom.binds", strings.TrimSuffix(fixture, "</Root>"), "decode"},
		{"large XML", "Custom.binds", fixture + strings.Repeat(" ", maxFileBytes), "1 MiB"},
		{"large selector", selector, "Custom\n" + strings.Repeat("x", maxFileBytes), "1 MiB"},
		{"wrong root", "Custom.binds", "<Other/>", "not Root"},
		{"empty selector", selector, "\n", "empty"},
		{"unknown selector", selector, "../Other\n", "no .binds file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			seed(t, root, selector, "Custom")
			seed(t, root, "Custom.binds", fixture)
			seed(t, root, tc.file, tc.contents)
			r, err := New(root)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.Resolve(context.Background(), []string{"Up"}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error=%v, want %s", err, tc.want)
			}
		})
	}
}

func TestPresetDoesNotFollowSymlinks(t *testing.T) {
	for _, file := range []string{selector, "Custom.binds"} {
		t.Run(file, func(t *testing.T) {
			root, other := t.TempDir(), t.TempDir()
			for name, data := range map[string]string{selector: "Custom", "Custom.binds": fixture} {
				if name == file {
					seed(t, other, name, data)
					if err := os.Symlink(filepath.Join(other, name), filepath.Join(root, name)); err != nil {
						t.Skipf("filesystem does not permit test symlinks: %v", err)
					}
				} else {
					seed(t, root, name, data)
				}
			}
			r, err := New(root)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.Resolve(context.Background(), []string{"Up"}); err == nil || !strings.Contains(err.Error(), "non-symlink") {
				t.Fatalf("symlink error=%v", err)
			}
		})
	}
}
