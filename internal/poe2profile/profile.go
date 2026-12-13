package poe2profile

import (
	"context"
	"net/url"
	"time"

	"github.com/qoli/WindowsAgent/internal/companion"
)

type character struct {
	ID, Name, League, Class string
	Level                   int
}

func (ch character) summary(ref string) obj {
	return obj{"name": ch.Name, "league": ch.League, "class": ch.Class, "level": ch.Level, "characterRef": ref}
}
func (p *provider) result(source string) obj {
	return obj{"realm": "poe2", "source": source, "fetchedAt": time.Now().UTC().Format(time.RFC3339), "accountBinding": p.binding}
}
func (p *provider) list(ctx context.Context, _ obj) (obj, *failure) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var data struct{ Characters []character }
	if f := p.request(ctx, endpoint, nil, &data); f != nil {
		return nil, f
	}
	if data.Characters == nil {
		return nil, fail("MISSING_ROSTER", 502)
	}
	roster := map[string]character{}
	seen := map[string]bool{}
	rows := make([]obj, 0, len(data.Characters))
	for _, ch := range data.Characters {
		if ch.ID == "" || seen[ch.ID] || ch.Name == "" || ch.Name == "." || ch.Name == ".." || ch.League == "" || ch.Class == "" || ch.Level < 1 {
			return nil, fail("INVALID_CHARACTER", 502)
		}
		seen[ch.ID] = true
		ref := companion.ID()
		for k, old := range p.roster {
			if old.ID == ch.ID {
				ref = k
				break
			}
		}
		roster[ref] = ch
		rows = append(rows, ch.summary(ref))
	}
	p.roster = roster
	r := p.result("ggg.characters")
	r["characters"] = rows
	return r, nil
}

type modifier struct {
	Description string `json:"description"`
}
type property struct {
	Name   string  `json:"name"`
	Values [][]any `json:"values"`
}
type socket struct {
	Group int    `json:"group"`
	Type  string `json:"type,omitempty"`
	Item  string `json:"item,omitempty"`
}
type item struct {
	Properties  []property `json:"properties,omitempty"`
	Sockets     []socket   `json:"sockets,omitempty"`
	Name        string     `json:"name,omitempty"`
	TypeLine    string     `json:"typeLine"`
	BaseType    string     `json:"baseType,omitempty"`
	InventoryID string     `json:"inventoryId,omitempty"`
	Support     bool       `json:"support,omitempty"`
	Socket      *int       `json:"socket,omitempty"`
	Rarity      string     `json:"rarity,omitempty"`
	Explicit    []modifier `json:"explicitMods,omitempty"`
	Implicit    []modifier `json:"implicitMods,omitempty"`
	Runes       []string   `json:"runeMods,omitempty"`
}
type equipped struct {
	item
	Children []item `json:"socketedItems"`
}

type characterDetail struct {
	character
	Equipment, Skills []equipped
}

// Fetch once per operation under the provider lock. Each Skill projects
// only its own fields from this response. The account and roster are shared.
func (p *provider) readCharacter(ctx context.Context, ref string) (obj, *characterDetail, *failure) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ch, ok := p.roster[ref]
	if !ok {
		return nil, nil, fail("CHARACTER_SELECTION_REQUIRED", 409)
	}
	var data struct{ Character characterDetail }
	if f := p.request(ctx, endpoint+"/"+url.PathEscape(ch.Name), nil, &data); f != nil {
		return nil, nil, f
	}
	current := data.Character
	if current.ID != ch.ID || current.Name != ch.Name || current.League != ch.League || current.Class != ch.Class {
		delete(p.roster, ref)
		return nil, nil, fail("CHARACTER_MISMATCH", 409)
	}
	r := p.result("ggg.character")
	r["character"] = current.summary(ref)
	return r, &current, nil
}

func (p *provider) profile(ctx context.Context, in obj) (obj, *failure) {
	r, current, f := p.readCharacter(ctx, in["characterRef"].(string))
	if f != nil {
		return nil, f
	}
	sections := obj{}
	for _, section := range in["sections"].([]any) {
		name := section.(string)
		items := current.Equipment
		if name == "skills" {
			items = current.Skills
		}
		if items == nil {
			sections[name] = obj{"coverage": "unknown"}
		} else {
			sections[name] = obj{"coverage": "returned", "items": items}
		}
	}
	r["sections"] = sections
	return r, nil
}
