package ruleinventory

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPortableIdentity(t *testing.T) {
	a, _ := FromFiles(map[string][]byte{"b": {}, "a": []byte("abc")})
	if len(a) != 2 || a[0].Path != "a" || a[1].Path != "b" {
		t.Fatal(a)
	}
	// Independent vector with explicit framing and a zero-length member.
	want := Hash([]byte("windows-rule-inventory-v1\n1\x00a\x003\x00ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad\n1\x00b\x000\x00e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855\n"))
	if Digest(a) != want {
		t.Fatalf("changed inventory framing: %s", Digest(a))
	}
	for _, s := range []string{"", ".", "..", "../x", "a/../x", "/b", "a//b", `C:\x`, `a\b`, "NUL.txt", "con", "nul .txt", "a.b ", "1.", "a\x00b", "x:y", "sub/LPT1.dat"} {
		if ValidatePath(s) == nil {
			t.Errorf("invalid path %q accepted", s)
		}
	}
	for _, f := range []map[string][]byte{{"X": {}, "x": {}}, {"Dir/a": {}, "dir/b": {}}, {"A": {}, "A/x": {}}} {
		if _, err := FromFiles(f); err == nil {
			t.Errorf("collision %v accepted", f)
		}
	}
	if Validate([]Entry{a[1], a[0]}) == nil || Validate([]Entry{a[1], a[1]}) == nil {
		t.Fatal("accepted unordered or duplicate inventory")
	}
}

func TestRejectAliases(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			file := filepath.Join(root, "a")
			if err := os.WriteFile(file, []byte("test"), 0600); err != nil {
				t.Fatal(err)
			}
			link := os.Link
			if kind == "symlink" {
				link = os.Symlink
			}
			if err := link(file, filepath.Join(root, "b")); err != nil {
				t.Skip(err)
			}
			if _, err := Read(root, "b", 32); err == nil {
				t.Fatal("read through alias")
			}
			if _, err := Scan(context.Background(), root, false, nil); err == nil {
				t.Fatal("scanned through alias")
			}
		})
	}
}
