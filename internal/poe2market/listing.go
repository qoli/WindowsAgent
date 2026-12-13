package poe2market

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Explicit projections only. Neither the listing (seller, stash, whisper,
// tokens) nor the original item (notes, encoded text) leaves this provider.
type price struct {
	Type     string  `json:"type"`
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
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

type modifier string

func (m *modifier) UnmarshalJSON(data []byte) error {
	var v struct{ Description string }
	if len(data) > 0 && data[0] == '"' {
		if err := json.Unmarshal(data, &v.Description); err != nil {
			return err
		}
	} else if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if v.Description == "" {
		return fmt.Errorf("missing modifier text")
	}
	*m = modifier(v.Description)
	return nil
}

type metrics struct {
	DPS          *float64 `json:"dps,omitempty"`
	PDPS         *float64 `json:"pdps,omitempty"`
	EDPS         *float64 `json:"edps,omitempty"`
	Armour       *float64 `json:"ar,omitempty"`
	Evasion      *float64 `json:"ev,omitempty"`
	EnergyShield *float64 `json:"es,omitempty"`
	DPSAdjusted  *bool    `json:"dps_aug,omitempty"`
}

func (m *metrics) UnmarshalJSON(data []byte) error {
	// Non-equipment such as support gems uses [] instead of an object.
	if len(data) > 0 && data[0] == '[' && len(bytes.TrimSpace(data[1:len(data)-1])) == 0 {
		return nil
	}
	type fields metrics
	return json.Unmarshal(data, (*fields)(m))
}

type item struct {
	TypeLine            string     `json:"typeLine"`
	BaseType            string     `json:"baseType,omitempty"`
	Name                string     `json:"name,omitempty"`
	Rarity              string     `json:"rarity,omitempty"`
	ItemLevel           *int       `json:"ilvl,omitempty"`
	StackSize           *int       `json:"stackSize,omitempty"`
	Identified          *bool      `json:"identified,omitempty"`
	Corrupted           *bool      `json:"corrupted,omitempty"`
	Support             *bool      `json:"support,omitempty"`
	Properties          []property `json:"properties,omitempty"`
	Requirements        []property `json:"requirements,omitempty"`
	SupportRequirements []property `json:"supportGemRequirements,omitempty"`
	Sockets             []socket   `json:"sockets,omitempty"`
	Extended            *metrics   `json:"extended,omitempty"`
	Implicit            []modifier `json:"implicitMods,omitempty"`
	Explicit            []modifier `json:"explicitMods,omitempty"`
	Runes               []modifier `json:"runeMods,omitempty"`
	Crafted             []modifier `json:"craftedMods,omitempty"`
	Enchant             []modifier `json:"enchantMods,omitempty"`
	Fractured           []modifier `json:"fracturedMods,omitempty"`
	Desecrated          []modifier `json:"desecratedMods,omitempty"`
}

type fetchRow struct {
	ID      string
	Listing struct {
		Indexed string
		Price   *price
		Fee     *int
	}
	Item struct {
		ID, League, Realm string
		item
	}
}

func itemSchema() obj {
	str := obj{"type": "string", "maxLength": 512}
	boolean := obj{"type": "boolean"}
	pair := obj{"type": "array", "minItems": 2, "maxItems": 2, "prefixItems": []obj{str, {"type": "integer"}}}
	properties := array(object(obj{"name": str, "values": array(pair, 32)}, "name", "values"), 64)
	metric := number(0)
	mods := array(text(2048), 32)
	return object(obj{
		"name": text(256), "typeLine": text(256), "baseType": text(256), "rarity": text(64),
		"ilvl": count(1000), "stackSize": count(1000000000), "identified": boolean, "corrupted": boolean, "support": boolean,
		"properties": properties, "requirements": properties, "supportGemRequirements": properties,
		"sockets":      array(object(obj{"group": count(128), "type": text(64), "item": text(256)}, "group"), 32),
		"extended":     object(obj{"dps": metric, "pdps": metric, "edps": metric, "ar": metric, "ev": metric, "es": metric, "dps_aug": boolean}),
		"implicitMods": mods, "explicitMods": mods, "runeMods": mods, "craftedMods": mods,
		"enchantMods": mods, "fracturedMods": mods, "desecratedMods": mods,
	}, "typeLine")
}

func searchOutput() obj {
	id := obj{"type": "string", "pattern": "^[0-9a-f]{64}$"}
	price := object(obj{"amount": obj{"type": "number", "exclusiveMinimum": 0}, "currency": text(128), "type": text(32)}, "amount", "currency", "type")
	price["type"] = []string{"object", "null"}
	listing := object(obj{
		"id": id, "rank": limit(10), "indexed": text(48), "price": price,
		"fee": obj{"type": []string{"integer", "null"}, "minimum": 0}, "item": itemSchema(),
	}, "id", "rank", "indexed", "price", "fee", "item")
	return output(obj{
		"league": text(96), "status": text(32), "sort": choice("asc", "desc"),
		"searchedAt": text(40), "searchId": text(4096), "searchUrl": text(5500),
		"total": count(1000000000), "requested": count(10), "returned": count(10),
		"coverage": choice("complete", "partial"), "missingIds": array(id, 10), "listings": array(listing, 10),
	}, "league", "status", "sort", "searchedAt", "searchId", "searchUrl", "total", "requested", "returned", "coverage", "missingIds", "listings")
}
