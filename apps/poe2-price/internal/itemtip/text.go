package itemtip

import (
	"strings"
	"unicode"
	"unicode/utf16"
)

// Read only a selected tooltip's bounded display strings, never a global
// text tree. A UI element may be a layout node without a label.
func (v *view) text(node uint64) string {
	return v.stringField(node + 856)
}

func (v *view) stringField(a uint64) string {
	n, cap := v.q(a+16), v.q(a+24)
	if n == 0 || n > 256 || cap < n || cap > 4096 {
		return ""
	}
	if cap >= 8 {
		a = v.q(a)
		if !valid(a) {
			return ""
		}
	}
	buf := make([]byte, (n+1)*2)
	if !v.fetch(a, buf) || le.Uint16(buf[n*2:]) != 0 {
		return ""
	}
	u := make([]uint16, n)
	for i := range u {
		u[i] = le.Uint16(buf[2*i:])
	}
	chars := utf16.Decode(u)
	for _, r := range chars {
		if (unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t') || r == unicode.ReplacementChar {
			return ""
		}
	}
	return strings.TrimSpace(string(chars))
}
func (v *view) labels(tip uint64) []string {
	next := []uint64{tip}
	seen := map[uint64]bool{}
	var out []string
	for depth := 0; len(next) > 0; depth++ {
		if !v.check(depth < 14 && len(next)+len(seen) <= 384, ErrLayout) {
			return nil
		}
		level := next
		next = nil
		for _, p := range level {
			if !v.check(!seen[p] && v.visible(p), ErrChanged) {
				return nil
			}
			seen[p] = true
			if s := v.text(p); s != "" {
				for _, line := range strings.Split(s, "\n") {
					if l := strings.TrimSpace(line); l != "" {
						out = append(out, l)
					}
				}
				if !v.check(len(out) <= 96, ErrLayout) {
					return nil
				}
			}
			for _, c := range v.children(p) {
				next = append(next, c.p)
			}
		}
	}
	return out
}
