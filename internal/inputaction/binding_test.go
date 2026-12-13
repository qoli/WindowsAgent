package inputaction

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/keybinding"
)

// The synthetic adapter has no filesystem or driver access. A new source
// can be wired without teaching the package parser or controller its ID.
func TestControllerUsesDeclaredResolverAndRevalidatesEvidence(t *testing.T) {
	const source = "fixture-controls-v1"
	for _, tc := range []struct{ name, want string }{
		{"valid", ""}, {"mutated evidence", "changed before injection"}, {"different key", "changed before injection"},
		{"forged evidence", "conflicts with input field"}, {"wrong count", "unexpected number"}, {"invalid key", "unsupported Windows input key"}, {"cancelled", "context canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			evidence := map[string]string{"profile": "a"}
			adapter := keybinding.Resolver{ID: source, RuleID: "Fixture.exe", Resolve: func(_ context.Context, controls []string) (keybinding.Match, error) {
				if len(controls) != 1 || controls[0] != "Select" {
					t.Fatalf("controls=%v", controls)
				}
				calls++
				m := keybinding.Match{Keys: []string{"Key_Space"}, Evidence: evidence}
				if calls == 2 {
					switch tc.name {
					case "mutated evidence":
						evidence["profile"] = "b"
					case "different key":
						m.Keys[0] = "Key_Enter"
					case "forged evidence":
						evidence["backend"] = "other"
					case "wrong count":
						m.Keys = nil
					case "invalid key":
						m.Keys[0] = "Key_Unknown"
					case "cancelled":
						cancel()
					}
				}
				return m, nil
			}}
			registry, err := keybinding.New(adapter)
			if err != nil {
				t.Fatal(err)
			}
			pkg := writeInputPackage(t, Selector{Constant: "select"}, map[string]Binding{"select": {Control: "Select"}})
			manifest := filepath.Join(pkg.Root, ManifestName)
			data, err := os.ReadFile(manifest)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(manifest, []byte(strings.Replace(string(data), pkg.Manifest.BindingSource.Type, source, 1)), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(pkg.Root); err == nil {
				t.Fatal("standalone loader accepted unregistered source")
			}
			if _, err := LoadForRule(pkg.Root, "Other.exe", registry); err == nil {
				t.Fatal("loaded another Rule's binding source")
			}
			pkg, err = LoadForRule(pkg.Root, "Fixture.exe", registry)
			if err != nil {
				t.Fatal(err)
			}
			driver := &recordingDriver{}
			controller, err := NewController(registry, driver, func() (foreground.Info, error) {
				return foreground.Info{ProcessID: 42, ExecutableName: "Fixture.exe", ExecutablePath: `C:\Fixture.exe`}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			output, err := controller.Run(ctx, pkg, map[string]any{}, "Fixture.exe")
			if calls != 2 {
				t.Fatalf("resolver calls=%d", calls)
			}
			if tc.want == "" {
				if err != nil || len(driver.requests) != 1 || !strings.Contains(string(output), `"profile":"a"`) {
					t.Fatalf("output=%s driver=%v err=%v", output, driver.requests, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) || len(driver.requests) != 0 {
				t.Fatalf("err=%v want=%q driver=%v", err, tc.want, driver.requests)
			}
			if tc.name == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation lost: %v", err)
			}
		})
	}
}

func TestCompoundBindingsRejectVirtualKeyAliases(t *testing.T) {
	resolver := keybinding.Resolver{ID: "fixture-controls-v1", RuleID: "Fixture.exe", Resolve: func(context.Context, []string) (keybinding.Match, error) {
		return keybinding.Match{Keys: []string{"Key_UpArrow", "Key_Up"}}, nil
	}}
	registry, err := keybinding.New(resolver)
	if err != nil {
		t.Fatal(err)
	}
	c := &Controller{bindings: registry}
	_, err = c.resolveBindings(context.Background(), BindingSource{Type: resolver.ID}, resolver.RuleID, Binding{Controls: []string{"One", "Two"}})
	if err == nil || !strings.Contains(err.Error(), "duplicate key") {
		t.Fatalf("error=%v", err)
	}
}
