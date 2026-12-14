package assistbackend

import (
	"context"
	"strings"
	"testing"
)

func TestElevatedHelperRejectsPathsAndRetiredOperations(t *testing.T) {
	for _, args := range [][]string{
		{"--assist-apply", "install", "stage", "catalog", "data", "true", "42", "43"},
		{"--assist-uninstall", "data", "42", "43"},
		{"--apply-bootstrap", "../bad", strings.Repeat("a", 64), "install", "false"},
		{"--apply-bootstrap", strings.Repeat("1", 32), strings.Repeat("a", 64), "update", "true"},
	} {
		if handled, err := RunElevatedHelper(context.Background(), args); !handled || err == nil {
			t.Fatal(args)
		}
	}
}
