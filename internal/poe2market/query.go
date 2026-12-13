package poe2market

import (
	"strconv"
	"strings"
)

func statID() obj {
	return obj{"type": "string", "maxLength": 128, "pattern": "^[a-z]+[.][a-zA-Z0-9_.|-]+$"}
}

func number(minimum int) obj { return obj{"type": "number", "minimum": minimum, "maximum": 1e9} }

func bounds() obj {
	r := object(obj{"min": number(0), "max": number(0)})
	r["minProperties"] = 1
	return r
}

func group(keys string, flags ...string) obj {
	fields := obj{}
	for _, k := range strings.Fields(keys) {
		fields[k] = bounds()
	}
	for _, k := range flags {
		fields[k] = obj{"type": "boolean"}
	}
	g := object(fields)
	g["minProperties"] = 1
	return g
}

func searchInput() obj {
	stat := object(obj{"id": statID(), "min": number(-1e9), "max": number(-1e9)}, "id")
	stats := array(stat, 12)
	stats["minItems"] = 1
	price := object(obj{"currency": obj{"type": "string", "maxLength": 48, "pattern": "^[a-z][a-z0-9_-]*$"}, "min": number(0), "max": number(0)}, "currency")
	schema := object(obj{
		"league": text(96), "term": text(128), "type": text(128), "name": text(128), "disc": choice("legacy"),
		"category": obj{"type": "string", "maxLength": 64, "pattern": "^[a-z]+([.][a-z0-9_]+)*$"},
		"rarity":   choice("normal", "magic", "rare", "unique", "uniquefoil", "nonunique"),
		"ilvl":     bounds(), "quality": bounds(),
		"equipment":    group("damage aps crit dps pdps edps reload_time ar ev es ward block spirit rune_sockets total_augment_sockets"),
		"requirements": group("lvl str dex int"),
		"misc":         group("gem_level gem_sockets area_level stack_size", "corrupted", "identified"),
		"stats":        stats, "price": price, "fee": bounds(),
		"status":  choice("securable", "available", "onlineleague", "online", "any"),
		"indexed": choice("1hour", "3hours", "12hours", "1day", "3days", "1week", "2weeks", "1month", "2months"),
		"sort":    choice("asc", "desc"), "limit": limit(10),
	}, "league")
	schema["anyOf"] = []obj{
		{"required": []string{"category"}}, {"required": []string{"name"}}, {"required": []string{"type"}},
		{"required": []string{"term"}}, {"required": []string{"stats"}}, {"required": []string{"equipment"}},
	}
	schema["dependentRequired"] = obj{"disc": []string{"type"}}
	schema["not"] = obj{"required": []string{"term"}, "anyOf": []obj{{"required": []string{"name"}}, {"required": []string{"type"}}}}
	return schema
}

func validLeague(s string) bool {
	return clean(s) && s != "." && s != ".." && !strings.ContainsAny(s, "/\\?#%")
}

func ordered(r obj) bool {
	lo, a := r["min"].(float64)
	hi, b := r["max"].(float64)
	return !a || !b || lo <= hi
}

func option(v any) obj { return obj{"option": v} }

func rangeValues(v obj) obj {
	value := obj{}
	for _, k := range []string{"min", "max"} {
		if n, ok := v[k]; ok {
			value[k] = n
		}
	}
	return value
}

// After the closed input schema, check cross-field constraints and translate
// only the supported filters. PoE2 uses one equipment group for both defences
// and damage, and keeps the gold fee separate from the seller's price.
func buildQuery(in obj) (obj, *failure) {
	if !validLeague(in["league"].(string)) {
		return nil, rejected()
	}
	status, ok := in["status"].(string)
	if !ok {
		status = "securable"
	}
	sort, ok := in["sort"].(string)
	if !ok {
		sort = "asc"
	}
	filters := obj{}
	q := obj{"status": option(status), "filters": filters}
	for _, k := range []string{"name", "type", "term"} {
		if s, ok := in[k].(string); ok {
			if !clean(s) {
				return nil, rejected()
			}
			q[k] = s
			if disc, ok := in["disc"]; ok && k != "term" {
				q[k] = obj{"option": s, "discriminator": disc}
			}
		}
	}
	add := func(group string, v obj) {
		if len(v) > 0 {
			filters[group] = obj{"filters": v}
		}
	}
	types, trade := obj{}, obj{}
	for _, k := range []string{"rarity", "category"} {
		if v, ok := in[k]; ok {
			types[k] = option(v)
		}
	}
	for _, k := range []string{"ilvl", "quality", "fee", "price"} {
		if v, ok := in[k].(obj); ok {
			if !ordered(v) {
				return nil, rejected()
			}
			switch k {
			case "fee":
				trade[k] = v
			case "price":
				value := rangeValues(v)
				value["option"] = v["currency"]
				trade[k] = value
			default:
				types[k] = v
			}
		}
	}
	if v, ok := in["indexed"]; ok {
		trade["indexed"] = option(v)
	}
	add("type_filters", types)
	add("trade_filters", trade)
	for key, group := range map[string]string{"equipment": "equipment_filters", "requirements": "req_filters", "misc": "misc_filters"} {
		fields, _ := in[key].(obj)
		values := obj{}
		for k, raw := range fields {
			switch v := raw.(type) {
			case bool:
				values[k] = option(strconv.FormatBool(v))
			case obj:
				if !ordered(v) {
					return nil, rejected()
				}
				values[k] = v
			}
		}
		add(group, values)
	}
	stats := []obj{}
	entries, _ := in["stats"].([]any)
	for _, raw := range entries {
		entry := raw.(obj)
		if !ordered(entry) {
			return nil, rejected()
		}
		f := obj{"id": entry["id"]}
		if value := rangeValues(entry); len(value) > 0 {
			f["value"] = value
		}
		stats = append(stats, f)
	}
	q["stats"] = []obj{{"type": "and", "filters": stats}}
	return obj{"query": q, "sort": obj{"price": sort}}, nil
}
