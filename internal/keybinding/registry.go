// Package keybinding connects Rule-scoped, read-only control resolvers to
// keyboard Actions. Only the host can supply the set of trusted adapters.
package keybinding

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const Literal = "literal-key-v1"

// Match contains one physical key per declared control, in the requested
// order, plus the adapter's flat provenance fields for the Action result.
type Match struct {
	Keys     []string
	Evidence map[string]string
}

type Resolver struct {
	ID      string
	RuleID  string
	Resolve func(context.Context, []string) (Match, error)
}

// Registry is immutable after construction. The zero value allows literals.
type Registry struct{ resolvers map[string]Resolver }

func New(resolvers ...Resolver) (Registry, error) {
	r := Registry{resolvers: make(map[string]Resolver, len(resolvers))}
	for _, resolver := range resolvers {
		if resolver.ID == "" || strings.TrimSpace(resolver.ID) != resolver.ID || resolver.ID == Literal || resolver.RuleID == "" || strings.TrimSpace(resolver.RuleID) != resolver.RuleID || resolver.Resolve == nil {
			return Registry{}, errors.New("binding resolver requires a distinct source, owning Rule and implementation")
		}
		if _, found := r.resolvers[resolver.ID]; found {
			return Registry{}, fmt.Errorf("duplicate binding source %q", resolver.ID)
		}
		r.resolvers[resolver.ID] = resolver
	}
	return r, nil
}

// Check is shared by package inspection and dispatch. It never reads user files.
func (r Registry) Check(source, ruleID string) error {
	if source == Literal {
		return nil
	}
	adapter, ok := r.resolvers[source]
	if !ok {
		return fmt.Errorf("input Action bindingSource type %q is unsupported", source)
	}
	if !strings.EqualFold(ruleID, adapter.RuleID) {
		return fmt.Errorf("binding source %q is not available to Rule %q", source, ruleID)
	}
	return nil
}

func (r Registry) Resolve(ctx context.Context, source, ruleID string, controls []string) (Match, error) {
	if err := ctx.Err(); err != nil {
		return Match{}, err
	}
	if source == Literal || len(controls) < 1 || len(controls) > 2 {
		return Match{}, errors.New("resolver requires one or two logical controls")
	}
	if err := r.Check(source, ruleID); err != nil {
		return Match{}, err
	}
	return r.resolvers[source].Resolve(ctx, append([]string(nil), controls...))
}
