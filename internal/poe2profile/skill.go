// Package poe2profile owns the PoE2 account projection and its read-only Skill.
package poe2profile

import (
	_ "embed"
	"net/http"
	"sync"
	"time"

	c "github.com/qoli/WindowsAgent/internal/companion"
)

//go:embed SKILL.md
var guide string

type obj = c.Object
type failure = c.Failure
type provider struct {
	mu                               sync.Mutex
	client                           *http.Client
	app, contact, redirect           string
	state, verifier                  string
	token, refresh, binding, subject string
	pendingUntil, expires, blocked   time.Time
	roster                           map[string]character
}

func object(fields obj, required ...string) obj {
	o := obj{"type": "object", "properties": fields, "additionalProperties": false}
	if len(required) > 0 {
		o["required"] = required
	}
	return o
}
func array(item obj) obj { return obj{"type": "array", "items": item} }

// New supplies the primary account routes. Additional Skills receive no
// reference to the profile provider, its HTTP client or its grant.
func New(additional ...c.Skill) (*c.Server, error) {
	p := &provider{client: &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	return p.server(additional...)
}
func (p *provider) server(additional ...c.Skill) (*c.Server, error) {
	str := obj{"type": "string"}
	text := obj{"type": "string", "minLength": 1, "maxLength": 512}
	character := object(obj{"characterRef": text, "name": text, "league": text, "class": text, "level": obj{"type": "integer", "minimum": 1}}, "characterRef", "name", "league", "class", "level")
	result := func(fields obj, required ...string) obj {
		fields["source"] = text
		fields["fetchedAt"] = text
		fields["accountBinding"] = text
		fields["realm"] = obj{"const": "poe2"}
		return object(fields, append(required, "source", "fetchedAt", "accountBinding", "realm")...)
	}
	mods := array(object(obj{"description": text}, "description"))
	pair := obj{"type": "array", "minItems": 2, "maxItems": 2, "prefixItems": []obj{str, {"type": "integer"}}}
	properties := array(object(obj{"name": str, "values": array(pair)}, "name", "values"))
	sockets := array(object(obj{"group": obj{"type": "integer"}, "type": str, "item": str}, "group"))
	item := func() obj {
		return obj{
			"name": str, "typeLine": str, "baseType": str, "inventoryId": str,
			"support": obj{"type": "boolean"}, "socket": obj{"type": "integer"}, "rarity": str,
			"explicitMods": mods, "implicitMods": mods, "runeMods": array(str),
			"properties": properties, "sockets": sockets,
		}
	}
	fields := item()
	children := array(object(item(), "typeLine"))
	children["type"] = []string{"array", "null"}
	fields["socketedItems"] = children
	section := object(obj{"coverage": obj{"enum": []string{"returned", "unknown"}}, "items": array(object(fields, "typeLine", "socketedItems"))}, "coverage")
	sections := object(obj{"equipment": section, "skills": section})
	sections["minProperties"] = 1
	selectSections := array(obj{"enum": []string{"skills", "equipment"}})
	selectSections["uniqueItems"] = true
	selectSections["minItems"] = 1
	selectSections["maxItems"] = 2
	profile := c.Skill{Metadata: c.Metadata{ID: "poe2.profile", Version: "1.0.0", Description: "Inspect PoE2 characters, equipped items and skills for leveling and Build comparisons.", Effects: []string{"account.read"}}, Guide: guide, Operations: map[string]c.Operation{
		"list-characters": {Input: object(obj{}), Output: result(obj{"characters": array(character)}, "characters"), Run: p.list},
		"get-profile":     {Input: object(obj{"characterRef": text, "sections": selectSections}, "characterRef", "sections"), Output: result(obj{"character": character, "sections": sections}, "character", "sections"), Run: p.profile},
	}}
	account := map[string]c.Operation{
		"status": {Input: object(obj{}), Output: object(obj{"accessValid": obj{"type": "boolean"}, "refreshAvailable": obj{"type": "boolean"}}, "accessValid", "refreshAvailable"), Run: p.status},
		"begin":  {Input: object(obj{"clientId": obj{"type": "string", "pattern": "^[a-zA-Z0-9_-]{1,96}$"}, "contact": obj{"type": "string", "pattern": "^[a-zA-Z0-9._+@-]{3,128}$"}, "port": obj{"type": "integer", "minimum": 1024, "maximum": 65535}}, "clientId", "contact", "port"), Output: object(obj{"url": str}, "url"), Run: p.begin},
		"finish": {Input: object(obj{"code": obj{"type": "string", "minLength": 1, "maxLength": 4096}, "state": text}, "code", "state"), Output: object(obj{"scope": text}, "scope"), Run: p.finish},
	}
	links := p.linkSkill(profile.Operations["list-characters"], text, character, result)
	return c.New(profile, account, append([]c.Skill{links}, additional...)...)
}
