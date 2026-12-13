package poe2profile

import (
	"context"
	_ "embed"

	c "github.com/qoli/WindowsAgent/internal/companion"
)

//go:embed skilllinks/SKILL.md
var linksGuide string

func (p *provider) linkSkill(roster c.Operation, text, character obj, result func(obj, ...string) obj) c.Skill {
	child := object(obj{"typeLine": text, "support": obj{"const": true}}, "typeLine")
	children := array(child)
	children["type"] = []string{"array", "null"}
	skill := object(obj{"typeLine": text, "socketedItems": children}, "typeLine", "socketedItems")
	links := obj{"oneOf": []obj{
		object(obj{"coverage": obj{"const": "unknown"}}, "coverage"),
		object(obj{"coverage": obj{"const": "returned"}, "items": array(skill)}, "coverage", "items"),
	}}
	return c.Skill{
		Metadata: c.Metadata{ID: "poe2.skill-links", Version: "1.0.0", Description: "Inspect only the skills and confirmed socketed supports of one PoE2 character.", Effects: []string{"account.read"}},
		Guide:    linksGuide,
		Operations: map[string]c.Operation{
			"list-characters": roster,
			"get-skill-links": {Input: object(obj{"characterRef": text}, "characterRef"), Output: result(obj{"character": character, "skills": links}, "character", "skills"), Run: p.skillLinks},
		},
	}
}

func (p *provider) skillLinks(ctx context.Context, in obj) (obj, *failure) {
	r, current, f := p.readCharacter(ctx, in["characterRef"].(string))
	if f != nil {
		return nil, f
	}
	if current.Skills == nil {
		r["skills"] = obj{"coverage": "unknown"}
		return r, nil
	}
	items := make([]obj, 0, len(current.Skills))
	for _, skill := range current.Skills {
		// A missing child list is different from an observed empty list.
		var children []obj
		if skill.Children != nil {
			children = make([]obj, 0, len(skill.Children))
			for _, item := range skill.Children {
				child := obj{"typeLine": item.TypeLine}
				if item.Support {
					child["support"] = true
				}
				children = append(children, child)
			}
		}
		items = append(items, obj{"typeLine": skill.TypeLine, "socketedItems": children})
	}
	r["skills"] = obj{"coverage": "returned", "items": items}
	return r, nil
}
