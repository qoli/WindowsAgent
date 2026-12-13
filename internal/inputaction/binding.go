package inputaction

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

type resolvedBinding struct {
	key, control string
	virtualKey   uint16
	provenance   map[string]string
}

// Re-read both keys and source evidence immediately before foreground
// revalidation. Lease release always uses the original resolved keys.
func (c *Controller) stableBindings(ctx context.Context, source BindingSource, ruleID string, b Binding) ([]resolvedBinding, error) {
	first, err := c.resolveBindings(ctx, source, ruleID, b)
	if err != nil {
		return nil, err
	}
	second, err := c.resolveBindings(ctx, source, ruleID, b)
	if err != nil {
		return nil, fmt.Errorf("revalidate input Action binding before injection: %w", err)
	}
	for i, item := range first {
		if item.key != second[i].key || !maps.Equal(item.provenance, second[i].provenance) {
			return nil, errors.New("input Action binding changed before injection")
		}
	}
	return first, ctx.Err()
}

func (c *Controller) resolveBindings(ctx context.Context, source BindingSource, ruleID string, b Binding) ([]resolvedBinding, error) {
	if source.Type == BindingSourceLiteral {
		code, err := windowsinput.VirtualKey(b.Key)
		if err != nil {
			return nil, err
		}
		return []resolvedBinding{{key: b.Key, virtualKey: code}}, nil
	}
	controls := b.Controls
	if len(controls) == 0 {
		controls = []string{b.Control}
	}
	match, err := c.bindings.Resolve(ctx, source.Type, ruleID, controls)
	if err != nil {
		return nil, err
	}
	if len(match.Keys) != len(controls) {
		return nil, errors.New("binding resolver returned an unexpected number of keys")
	}
	// Source evidence must never replace host-owned input or lease facts.
	for field := range match.Evidence {
		if field == "" || strings.TrimSpace(field) != field {
			return nil, errors.New("non-canonical binding evidence field")
		}
		switch field {
		case "schemaVersion", "selection", "bindingSource", "backend", "control", "controls", "key", "keys", "scanCode", "scanCodes", "extended", "extendedKeys", "holdMs", "operation", "leaseId", "leaseMs", "leaseState", "releaseReason":
			return nil, fmt.Errorf("binding evidence conflicts with input field %q", field)
		}
	}
	provenance := maps.Clone(match.Evidence)
	seen := map[uint16]bool{}
	result := make([]resolvedBinding, len(controls))
	for i, key := range match.Keys {
		code, err := windowsinput.VirtualKey(key)
		if err != nil {
			return nil, fmt.Errorf("resolve control %s: %w", controls[i], err)
		}
		if seen[code] {
			return nil, fmt.Errorf("compound key hold resolves duplicate key %s", key)
		}
		seen[code] = true
		result[i] = resolvedBinding{key: key, virtualKey: code, control: controls[i], provenance: provenance}
	}
	return result, nil
}

func (b resolvedBinding) addEvidence(result map[string]any) {
	for field, value := range b.provenance {
		result[field] = value
	}
}
