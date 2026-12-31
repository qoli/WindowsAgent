package itemtip

// Only read the selected item's displayed identity, rarity, corruption and
// stack count. Do not enumerate modifiers or follow socket contents.
type Identity struct {
	Base      string
	Rarity    string
	Corrupted bool
	Stack     int
}

func (v *view) components(entity uint64) (base, mods, stack uint64) {
	detail := v.ptr(entity + 8)
	directory := v.ptr(detail + 40)
	items, count := v.vector(entity+16, 8)
	entries, n := v.vector(directory+40, 16)
	for i := 0; i < n && v.err == nil; i++ {
		record := entries + uint64(i*16)
		word := v.q(record)
		var name [6]byte
		if !v.fetch(word, name[:5]) {
			return
		}
		var target *uint64
		switch string(name[:5]) {
		case "Base\x00":
			target = &base
		case "Mods\x00":
			target = &mods
		case "Stack":
			if !v.fetch(word+5, name[5:]) || name[5] != 0 {
				continue
			}
			target = &stack
		default:
			continue
		}
		idx := uint64(v.u32(record + 8))
		if !v.check(*target == 0 && idx < uint64(count), ErrLayout) {
			return
		}
		*target = v.ptr(items + 8*idx)
	}
	return
}

func (v *view) vector(at, stride uint64) (uint64, int) {
	var data [24]byte
	if !v.fetch(at, data[:]) {
		return 0, 0
	}
	a, b, c := le.Uint64(data[:]), le.Uint64(data[8:]), le.Uint64(data[16:])
	if a == 0 && b == 0 && c == 0 {
		return 0, 0
	}
	if !v.check(valid(a) && a <= b && b <= c && c < top && (b-a)%stride == 0 && (c-a)%stride == 0 && (b-a)/stride <= 256, ErrLayout) {
		return 0, 0
	}
	return a, int((b - a) / stride)
}

func (v *view) identity(entity uint64) Identity {
	base, mods, stack := v.components(entity)
	if !v.check(base != 0 && base != mods && base != stack && (mods == 0 || mods != stack), ErrLayout) {
		return Identity{}
	}
	row := v.q(base + 16)
	if !v.check(row >= 65536 && row < top, ErrLayout) {
		return Identity{}
	}
	id := Identity{Base: v.stringField(row + 48), Stack: 1}
	var flags [1]byte
	v.fetch(base+199, flags[:])
	id.Corrupted = flags[0]&1 != 0
	if mods != 0 {
		rarity := v.u32(mods + 148)
		if rarity < 4 {
			id.Rarity = [...]string{"normal", "magic", "rare", "unique"}[rarity]
		}
	}
	if stack != 0 {
		id.Stack = int(v.u32(stack + 24))
		if mods == 0 {
			id.Rarity = "currency"
		}
	}
	if !v.check(id.Base != "" && id.Stack > 0 && id.Stack <= 1000000, ErrLayout) {
		return Identity{}
	}
	return id
}
