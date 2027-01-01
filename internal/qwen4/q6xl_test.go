package qwen4

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQ6XLAssets(t *testing.T) {
	pack := t.TempDir()
	ple := filepath.Join(pack, "Qwen4-35B-A3B-UD-Q6_K_XL-00002-of-00002.gguf")
	if !q6XLAsset("--ple-gguf", ple) || q6XLAsset("--ple-gguf", strings.Replace(ple, "Q6_K_XL", "IQ4_XS", 1)) {
		t.Fatal("incorrect PLE shard selection")
	}
	if q6XLAsset("--pack", pack) {
		t.Fatal("accepted missing expert index")
	}
	var rows []string
	for i := range 40 {
		rows = append(rows, fmt.Sprintf("%d 14 14 0 1 2 3 4\n", i))
	}
	all := strings.Join(rows, "")
	for _, tc := range []struct {
		rows string
		ok   bool
	}{
		{all, true}, {all + rows[0], false}, {all[len(rows[0]):], false},
		{strings.Replace(all, "14 14", "23 12", 1), false},
		{strings.Replace(all, "14 14", "14 12", 1), false},
		{strings.Replace(all, rows[1], rows[0], 1), false},
		{strings.Replace(all, rows[1], "1 14 14\n", 1), false},
	} {
		data := []byte("# strata native experts v3\n" + tc.rows)
		if err := os.WriteFile(filepath.Join(pack, "native_experts.txt"), data, 0600); err != nil {
			t.Fatal(err)
		}
		if q6XLAsset("--pack", pack) != tc.ok {
			t.Fatalf("unexpected validation result for %q", tc.rows)
		}
	}
}
