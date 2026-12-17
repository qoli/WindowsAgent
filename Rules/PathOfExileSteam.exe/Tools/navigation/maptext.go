package main

// Line structure of the right-aligned area text. A bright orange effect
// covering the minimap is insufficient: require horizontal whitespace.
func areaText(rows [106]int) bool {
	strong, gaps, total := 0, 0, 0
	for _, lo := range [...]int{10, 37, 67, 94} {
		hi := min(lo+15, len(rows))
		count := 0
		for _, n := range rows[lo:hi] {
			count += n
		}
		if count >= (hi-lo)*10 {
			strong++
		}
		total += count
	}
	for _, lo := range [...]int{27, 55, 84} {
		mass := 0
		for _, n := range rows[lo : lo+7] {
			mass += n
		}
		if mass <= max(14, total*18*7/(100*57)) {
			gaps++
		}
	}
	return strong >= 3 && gaps >= 2
}
