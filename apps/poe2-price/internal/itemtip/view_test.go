package itemtip

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"
	"unicode/utf16"
)

// A synthetic bounded layout. Deliberately leave the previously hovered
// item's tooltip invalid. Following its data would make a good read fail.
type fixture struct {
	data                                                                       []byte
	next                                                                       uint64
	slot, root, stash, bag, focus, other, owner, tip, entity, base, mods, text uint64
	before                                                                     func(uint64)
}

func (m *fixture) alloc() uint64          { p := m.next; m.next += 0x1000; return p }
func (m *fixture) u64(p, n uint64)        { le.PutUint64(m.data[p:], n) }
func (m *fixture) u32(p uint64, n uint32) { le.PutUint32(m.data[p:], n) }
func (m *fixture) rect(p uint64, b box) {
	for i, k := range []uint64{256, 260, 624, 628} {
		m.u32(p+k, math.Float32bits(float32(b[i])))
	}
}
func (m *fixture) label(p uint64, s string) {
	u := utf16.Encode([]rune(s))
	m.u64(p+16, uint64(len(u)))
	m.u64(p+24, 7)
	if len(u) > 7 {
		dst := m.alloc()
		m.u64(p, dst)
		m.u64(p+24, 127)
		p = dst
	}
	for i, c := range append(u, 0) {
		le.PutUint16(m.data[p+uint64(i*2):], c)
	}
}
func (m *fixture) span(at, start, size uint64) {
	m.u64(at, start)
	m.u64(at+8, start+size)
	m.u64(at+16, start+size)
}
func (m *fixture) children(node uint64, kids ...uint64) {
	b := m.alloc()
	m.span(node+16, b, uint64(len(kids)*8))
	for i, k := range kids {
		m.u64(b+uint64(i*8), k)
	}
}
func (m *fixture) path(from uint64, indices ...int) uint64 {
	for _, i := range indices {
		vec := le.Uint64(m.data[from+16:])
		if vec == 0 {
			vec = m.alloc()
		}
		size := max(le.Uint64(m.data[from+24:]), vec+uint64((i+1)*8)) - vec
		m.span(from+16, vec, size)
		n := m.node(box{})
		m.u64(vec+uint64(i*8), n)
		from = n
	}
	return from
}
func (m *fixture) node(b box) uint64 {
	n := m.alloc()
	m.u64(n+8, n)
	m.u32(n+360, 0x442ef1)
	m.rect(n, b)
	return n
}
func (m *fixture) view() *view {
	return &view{ctx: context.Background(), current: func() bool { return true }, read: func(a uint64, p []byte) error {
		if m.before != nil {
			m.before(a)
		}
		if a+uint64(len(p)) > uint64(len(m.data)) {
			return ErrLayout
		}
		copy(p, m.data[a:])
		return nil
	}}
}
func makeFixture() *fixture {
	m := &fixture{data: make([]byte, 1<<20), next: 0x10000}
	m.slot = m.alloc()
	game, active, state := m.alloc(), m.alloc(), m.alloc()
	m.root = m.node(box{})
	m.u64(m.slot, game)
	m.u64(game+16, active)
	m.u64(active, state)
	m.u64(state+0x308, m.root)
	group := m.path(m.root, 22, 2)
	m.stash = m.path(group, 0, 0, 0, 0, 1, 11, 0, 0, 0)
	m.bag = m.path(group, 1, 0, 0, 0, 0, 2)
	m.rect(m.stash, box{0, 0, 933, 933})
	m.rect(m.bag, box{10, 10, 933, 389})
	m.focus = m.node(box{466, 0, 77, 155})
	m.u32(m.focus+360, 0x503ef3)
	m.owner = m.node(box{467, 0, 78, 156})
	m.other = m.node(box{467, 156, 78, 156})
	m.children(m.stash, m.other, m.owner, m.focus)
	stale := m.alloc()
	m.span(m.other+288, stale, 32)
	m.tip = m.node(box{78, 0, 867, 490})
	attachment := m.alloc()
	m.u64(attachment, m.tip)
	m.span(m.owner+288, attachment, 32)
	m.u64(m.tip+184, m.owner)
	m.text = m.node(box{})
	m.label(m.text+856, "示例長弓\n+10最大生命")
	m.children(m.tip, m.text)
	m.entity = m.alloc()
	m.u64(m.owner+1248, m.entity)
	detail, tab, items, entries := m.alloc(), m.alloc(), m.alloc(), m.alloc()
	m.u64(m.entity+8, detail)
	m.u64(detail+40, tab)
	m.span(m.entity+16, items, 16)
	m.span(tab+40, entries, 32)
	m.mods, m.base = m.alloc(), m.alloc()
	for i, c := range []string{"Mods", "Base"} {
		k := m.alloc()
		copy(m.data[k:], c)
		m.u64(entries+uint64(16*i), k)
		m.u32(entries+uint64(16*i+8), uint32(i))
	}
	m.u64(items, m.mods)
	m.u64(items+8, m.base)
	row := m.alloc()
	m.u64(m.base+16, row)
	m.label(row+48, "長弓")
	m.u32(m.mods+148, 1)
	return m
}
func TestSelectionFollowsHighlight(t *testing.T) {
	for _, surface := range []string{"stash", "inventory"} {
		t.Run(surface, func(t *testing.T) {
			m := makeFixture()
			if surface == "inventory" {
				m.children(m.stash, m.other)
				m.rect(m.focus, box{778, 311, 78, 78})
				m.rect(m.owner, box{778, 311, 78, 78})
				m.children(m.bag, m.focus, m.owner)
			}
			m.before = func(a uint64) {
				if a == m.other+1248 || a == m.other+288 || a == m.focus+1248 {
					t.Fatal("unselected item inspected")
				}
			}
			v := m.view()
			p, err := v.observe(m.slot)
			if err != nil || p.Surface != surface || p.Base != "長弓" || p.Rarity != "magic" || p.Corrupted || p.Stack != 1 || !slices.Equal(p.Lines, []string{"示例長弓", "+10最大生命"}) {
				t.Fatalf("panel=%+v err=%v", p, err)
			}
		})
	}
}
func TestRejectStaleSelection(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
		edit func(*fixture)
	}{
		{"no highlight", ErrNoSelection, func(m *fixture) { m.children(m.stash, m.other, m.owner) }},
		{"empty cell", ErrEmpty, func(m *fixture) { m.rect(m.focus, box{0, 0, 78, 78}) }},
		{"other side empty", ErrEmpty, func(m *fixture) {
			m.children(m.stash, m.owner, m.other)
			m.children(m.bag, m.focus)
			m.rect(m.focus, box{0, 0, 78, 78})
		}},
		{"both sides", ErrAmbiguous, func(m *fixture) { p := m.node(box{0, 0, 78, 78}); m.u32(p+360, 0x503ef3); m.children(m.bag, p) }},
		{"two matches", ErrAmbiguous, func(m *fixture) { m.rect(m.other, box{467, 0, 78, 156}) }},
		{"wrong owner", ErrNoTip, func(m *fixture) { m.u64(m.tip+184, m.other) }},
		{"no attachment", ErrNoTip, func(m *fixture) { m.span(m.owner+288, 0, 0) }},
		{"hidden tip", ErrNoTip, func(m *fixture) { m.u32(m.tip+360, 0) }},
		{"hidden slot", ErrEmpty, func(m *fixture) { m.u32(m.owner+360, 0) }},
		{"malformed component vector", ErrLayout, func(m *fixture) { m.u64(m.entity+16, 0) }},
		{"cyclic tooltip", ErrChanged, func(m *fixture) { m.children(m.text, m.tip) }},
		{"focus moved", ErrChanged, func(m *fixture) {
			m.before = func(a uint64) {
				if a == m.text+856+16 {
					m.rect(m.focus, box{467, 0, 78, 156})
				}
			}
		}},
		{"corruption changed", ErrChanged, func(m *fixture) {
			m.before = func(a uint64) {
				if a == m.text+856+16 {
					m.data[m.base+199] = 1
				}
			}
		}},
		{"tooltip rewritten", ErrChanged, func(m *fixture) {
			n := 0
			m.before = func(a uint64) {
				if a == m.text+856+16 {
					n++
					if n == 2 {
						m.label(m.text+856, "另一件")
					}
				}
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := makeFixture()
			tc.edit(m)
			got, err := m.view().observe(m.slot)
			if !errors.Is(err, tc.want) || got.Base != "" || got.Lines != nil {
				t.Fatalf("%v %+v", err, got)
			}
		})
	}
}
func TestReadCancellationAndBudget(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*view)
		want error
	}{
		{"cancelled", func(v *view) { ctx, cancel := context.WithCancel(v.ctx); cancel(); v.ctx = ctx }, context.Canceled},
		{"lost focus", func(v *view) { v.current = func() bool { return false } }, ErrFocus},
		{"call bound", func(v *view) { v.calls = 24000 }, ErrLayout},
		{"byte bound", func(v *view) { v.bytes = 304 << 20 }, ErrLayout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := makeFixture()
			v := m.view()
			tc.edit(v)
			if _, err := v.observe(m.slot); !errors.Is(err, tc.want) {
				t.Fatal(err)
			}
		})
	}
}

func TestCheckedGameImage(t *testing.T) {
	// One 31-byte UI reference crosses the chunk boundary. Data outside the
	// executable section must never match. Duplicate or missing hits fail.
	const start = 0x1000
	const length = (1 << 20) + 512
	const base = 0x1000000
	const block = 1 << 20
	for _, tc := range []struct {
		name  string
		hits  []int
		badPE bool
		ok    bool
	}{
		{"cross-block", []int{block - 6}, false, true},
		{"first", []int{0}, false, true},
		{"last", []int{length - len(anchor)}, false, true},
		{"ambiguous", []int{0, block}, false, false},
		{"none", nil, false, false},
		{"other section", []int{-128}, false, false},
		{"wrong platform", []int{512}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := make([]byte, start+length+1024)
			copy(b, "MZ")
			le.PutUint32(b[60:], 128)
			copy(b[128:], "PE\x00\x00")
			if !tc.badPE {
				le.PutUint16(b[132:], 0x8664)
			}
			le.PutUint16(b[134:], 1)
			le.PutUint16(b[148:], 240)
			header := b[392:]
			copy(header, ".text")
			le.PutUint32(header[8:], length)
			le.PutUint32(header[12:], start)
			le.PutUint32(header[36:], 0x20000000)
			slot := start + length
			for _, at := range tc.hits {
				target := start + at
				copy(b[target:], anchor)
				le.PutUint32(b[target+3:], uint32(slot-target-7))
			}
			v := &view{ctx: context.Background(), current: func() bool { return true }, read: func(a uint64, p []byte) error {
				if a < base || a-base+uint64(len(p)) > uint64(len(b)) {
					t.Fatal("out of module")
				}
				copy(p, b[a-base:])
				return nil
			}}
			got := v.stateSlot(base, uint64(len(b)))
			if tc.ok && (got != uint64(base+slot) || v.err != nil) || !tc.ok && (got != 0 || v.err != ErrLayout) {
				t.Fatal("unexpected reference validation", got != 0, v.err)
			}
		})
	}
}
