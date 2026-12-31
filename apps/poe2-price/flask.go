package main

import (
	_ "embed"
	"encoding/csv"
	"strings"
)

// Only the templates are needed on Windows. The bridge independently
// resolves the base, prefix/suffix, stat direction and numeric range.
//
//go:embed flask_affixes.csv
var flaskTable string

var flaskTemplates = func() modifierIndex {
	rows, err := csv.NewReader(strings.NewReader(flaskTable)).ReadAll()
	if err != nil {
		panic(err)
	}
	index := modifierIndex{}
	for _, row := range rows[1:] {
		index[row[2]] = struct{}{}
	}
	return index
}()

// Memory and OCR use a generic equipment heading. Always resolve the
// catalog base first, even when a modifier follows the base in the name.
func (it *Item) projectFlask(base Base, lines []string) {
	if base.Group == "flask" && it.affixes != nil && it.Rarity != "unique" {
		it.affixes, it.missingSource = flaskTemplates.project(lines, it.Advanced)
	}
}
