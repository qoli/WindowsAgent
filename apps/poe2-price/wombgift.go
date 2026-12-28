package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Wombgifts say Currency on the clipboard but are individually listed.
// Hiveblood is a property of this exact gift, not a quantity or a rate.
type wombgiftSpec struct {
	Level     int `json:"level"`
	Hiveblood int `json:"hiveblood"`
}

var bloodProperty = regexp.MustCompile(`^(?:需要([1-9][0-9]{0,5})巢裔之血|requires([1-9][0-9]{0,5})hiveblood)$`)

func wombgiftName(s string) bool {
	n := key(s)
	return strings.HasSuffix(n, "之胎贈") || strings.HasSuffix(n, "wombgift")
}

func wombgiftClass(s string) bool {
	switch key(s) {
	case "胎贈", "wombgift", "wombgifts":
		return true
	}
	return false
}

func isWombgift(it Item) bool {
	return wombgiftClass(it.Class) || wombgiftName(it.Base)
}

func readWombgift(lines []string) *wombgiftSpec {
	var g wombgiftSpec
	for _, s := range lines {
		if s == "--------" || itemNote(s) {
			break
		}
		if s == "" {
			continue
		}
		if level := value(s, "物品等級", "Item Level"); level != "" {
			n, err := strconv.Atoi(level)
			if err != nil || n < 1 || n > 100 || strconv.Itoa(n) != level || g.Level != 0 {
				return nil
			}
			g.Level = n
		} else if m := bloodProperty.FindStringSubmatch(key(s)); m != nil && g.Hiveblood == 0 {
			g.Hiveblood, _ = strconv.Atoi(m[1] + m[2])
		} else {
			return nil
		}
	}
	if g.Level == 0 || g.Hiveblood == 0 {
		return nil
	}
	return &g
}

func (it Item) wombgiftIdentity(c Catalog) (string, bool) {
	if it.Rarity != "currency" || it.Name != it.Base || it.Stack != 1 || it.Corrupted || it.Unidentified ||
		!wombgiftClass(it.Class) || it.wombgift == nil || it.Metrics["ilvl"] != float64(it.wombgift.Level) {
		return "", false
	}
	b, ok := c.Resolve(it)
	return b.EN, ok && b.Group == "wombgift" && strings.HasSuffix(b.EN, " Wombgift")
}

func (g wombgiftSpec) detail() string {
	return fmt.Sprintf("物等 %d  ·  巢裔之血 %d", g.Level, g.Hiveblood)
}
