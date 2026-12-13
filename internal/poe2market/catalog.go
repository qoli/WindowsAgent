package poe2market

import (
	"context"
	"strings"
	"unicode"

	c "github.com/qoli/WindowsAgent/internal/companion"
)

func (p *provider) catalogOperations() map[string]c.Operation {
	option := object(obj{"id": text(96), "text": text(256)}, "id", "text")
	filterFields := obj{}
	for key := range filterGroups {
		filterFields[key] = array(option, 256)
	}
	find := func(kind string, fields obj, required ...string) c.Operation {
		return c.Operation{
			Input:  object(obj{"text": text(128), "group": text(32), "limit": limit(30)}, "text"),
			Output: output(obj{"groups": array(text(32), 64), "total": count(100000), "matches": array(object(fields, required...), 30)}, "groups", "total", "matches"),
			Run:    func(ctx context.Context, in obj) (obj, *failure) { return p.find(ctx, kind, in) },
		}
	}
	return map[string]c.Operation{
		"list-leagues": {Input: object(obj{}), Output: output(obj{"leagues": array(option, 128)}, "leagues"), Run: p.leagues},
		"get-filters":  {Input: object(obj{}), Output: output(filterFields, "status", "category", "rarity", "price", "indexed"), Run: p.filters},
		"find-items":   find("items", obj{"group": text(32), "type": text(128), "name": text(128), "text": text(256), "disc": text(64), "unique": obj{"type": "boolean"}}, "group", "type", "text"),
		"find-stats":   find("stats", obj{"group": text(32), "id": statID(), "text": text(512)}, "group", "id", "text"),
	}
}

func clean(s string) bool {
	return s != "" && s == strings.TrimSpace(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}
func limit(max int) obj { return obj{"type": "integer", "minimum": 1, "maximum": max} }
func sampleSize(in obj) int {
	if n, ok := in["limit"].(float64); ok {
		return int(n)
	}
	return 10
}

func (p *provider) leagues(ctx context.Context, _ obj) (obj, *failure) {
	var data struct {
		Result []struct{ ID, Text, Realm string }
	}
	if f := p.request(ctx, "data", "data/leagues", nil, &data); f != nil {
		return nil, f
	}
	leagues := []obj{}
	for _, v := range data.Result {
		if v.Realm != "poe2" {
			continue
		}
		if !validLeague(v.ID) || v.Text == "" {
			return nil, invalid()
		}
		leagues = append(leagues, obj{"id": v.ID, "text": v.Text})
	}
	if len(leagues) == 0 {
		return nil, invalid()
	}
	o := evidence()
	o["leagues"] = leagues
	return o, nil
}

var filterGroups = map[string]string{
	"status": "status_filters", "category": "type_filters", "rarity": "type_filters", "price": "trade_filters", "indexed": "trade_filters",
}

func (p *provider) filters(ctx context.Context, _ obj) (obj, *failure) {
	var data struct {
		Result []struct {
			ID      string
			Filters []struct {
				ID     string
				Option struct {
					Options []struct {
						ID   *string
						Text string
					}
				}
			}
		}
	}
	if f := p.request(ctx, "data", "data/filters", nil, &data); f != nil {
		return nil, f
	}
	out := evidence()
	for _, g := range data.Result {
		for _, field := range g.Filters {
			group, ok := filterGroups[field.ID]
			if !ok || g.ID != group {
				continue
			}
			options := []obj{}
			for _, option := range field.Option.Options {
				if option.ID == nil {
					continue
				} // the site's unset option
				options = append(options, obj{"id": *option.ID, "text": option.Text})
			}
			if len(options) == 0 || out[field.ID] != nil {
				return nil, invalid()
			}
			out[field.ID] = options
		}
	}
	for key := range filterGroups {
		if out[key] == nil {
			return nil, invalid()
		}
	}
	return out, nil
}

type catalogEntry struct {
	ID, Name, Type, Text, Disc string
	Flags                      struct{ Unique bool }
}

func (p *provider) find(ctx context.Context, kind string, in obj) (obj, *failure) {
	needle := strings.ToLower(in["text"].(string))
	group, _ := in["group"].(string)
	if !clean(needle) || (group != "" && !clean(group)) {
		return nil, rejected()
	}
	var data struct {
		Result []struct {
			ID      string
			Entries []catalogEntry
		}
	}
	if f := p.request(ctx, "data", "data/"+kind, nil, &data); f != nil {
		return nil, f
	}
	if len(data.Result) == 0 {
		return nil, invalid()
	}
	matches := []obj{}
	groups := []string{}
	total := 0
	for _, g := range data.Result {
		if !clean(g.ID) || g.Entries == nil {
			return nil, invalid()
		}
		groups = append(groups, g.ID)
		if group != "" && g.ID != group {
			continue
		}
		for _, e := range g.Entries {
			label := e.Text
			if kind == "items" && label == "" {
				label = e.Type
			}
			if label == "" || kind == "stats" && e.ID == "" || kind == "items" && e.Type == "" {
				return nil, invalid()
			}
			if !strings.Contains(strings.ToLower(label), needle) && !strings.Contains(strings.ToLower(e.ID), needle) {
				continue
			}
			total++
			if len(matches) >= sampleSize(in) {
				continue
			}
			row := obj{"group": g.ID, "text": label}
			if kind == "stats" {
				row["id"] = e.ID
			} else {
				row["type"], row["unique"] = e.Type, e.Flags.Unique
				if e.Name != "" {
					row["name"] = e.Name
				}
				if e.Disc != "" {
					row["disc"] = e.Disc
				}
			}
			matches = append(matches, row)
		}
	}
	o := evidence()
	o["groups"], o["total"], o["matches"] = groups, total, matches
	return o, nil
}
