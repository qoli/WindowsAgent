// Package poe2market provides anonymous read-only access to the PoE2 trade site.
package poe2market

import (
	"context"
	_ "embed"
	"net/http"
	"time"

	c "github.com/qoli/WindowsAgent/internal/companion"
)

//go:embed SKILL.md
var guide string

type obj = c.Object
type failure = c.Failure

const source = "ggg.trade2"
const version = "1.0.0"

func object(fields obj, required ...string) obj {
	o := obj{"type": "object", "properties": fields, "additionalProperties": false}
	if len(required) > 0 {
		o["required"] = required
	}
	return o
}
func array(item obj, max int) obj { return obj{"type": "array", "items": item, "maxItems": max} }
func text(max int) obj            { return obj{"type": "string", "minLength": 1, "maxLength": max} }
func choice(values ...string) obj { return obj{"enum": values} }
func count(max int) obj           { return obj{"type": "integer", "minimum": 0, "maximum": max} }
func output(fields obj, required ...string) obj {
	fields["source"] = obj{"const": source}
	fields["realm"] = obj{"const": "poe2"}
	fields["fetchedAt"] = text(40)
	return object(fields, append(required, "source", "realm", "fetchedAt")...)
}
func evidence() obj { return obj{"source": source, "realm": "poe2", "fetchedAt": stamp()} }
func stamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// Skill has its own client and cooldown. Never attach the account transport,
// browser state, or any caller-provided HTTP options.
func Skill() c.Skill { return newSkill(nil) }

func newSkill(transport http.RoundTripper) c.Skill {
	p := &provider{client: &http.Client{Transport: transport, Timeout: 12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		blocked: make(map[string]time.Time)}
	ops := p.catalogOperations()
	ops["search"] = c.Operation{Input: searchInput(), Output: searchOutput(), Run: p.search}
	for name, op := range ops {
		op.Run = p.bounded(op.Run)
		ops[name] = op
	}
	return c.Skill{
		Metadata: c.Metadata{ID: "poe2.market", Version: version, Effects: []string{"public.read"},
			Description: "Search PoE2 trade listings by league, item, stats, requirements, gold fee and price. Inspect public offers without an account or game."},
		Guide: guide, Operations: ops,
	}
}

// Bound the complete search and fetch within one client request. Reject
// concurrent market reads instead of queuing stale work behind the provider.
func (p *provider) bounded(call c.Call) c.Call {
	return func(ctx context.Context, in obj) (obj, *failure) {
		ctx, cancel := context.WithTimeout(ctx, 22*time.Second)
		defer cancel()
		if !p.mu.TryLock() {
			return nil, &failure{Code: "MARKET_BUSY", Status: 429, RetryAfter: 1}
		}
		defer p.mu.Unlock()
		return call(ctx, in)
	}
}
