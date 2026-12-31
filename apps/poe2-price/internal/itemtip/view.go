// Package itemtip reads one foreground Path of Exile 2 item presentation.
// It has no service, clipboard, input, OCR or Rule runtime dependencies.
package itemtip

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
)

var ErrFocus = errors.New("game focus changed")
var ErrLayout = errors.New("unsupported game layout")
var ErrChanged = errors.New("tooltip changed")

type view struct {
	ctx     context.Context
	read    func(uint64, []byte) error
	current func() bool
	calls   int
	bytes   int
	err     error
}

const top = 0x7ffffffff000

func valid(a uint64) bool { return a >= 65536 && a < top && a%8 == 0 }
func (v *view) check(ok bool, err error) bool {
	if !ok && v.err == nil {
		v.err = err
	}
	return v.err == nil
}
func (v *view) fetch(a uint64, b []byte) bool {
	if v.err != nil {
		return false
	}
	if v.ctx.Err() != nil {
		v.err = v.ctx.Err()
		return false
	}
	v.calls++
	v.bytes += len(b)
	if !v.check(v.calls <= 24000 && v.bytes <= 304<<20 && len(b) > 0 && a >= 65536 && a < top && uint64(len(b)) <= top-a, ErrLayout) {
		return false
	}
	if v.calls%128 == 1 || len(b) > 8192 {
		if !v.check(v.current(), ErrFocus) {
			return false
		}
	}
	v.err = v.read(a, b)
	return v.err == nil
}

var le = binary.LittleEndian

func (v *view) q(a uint64) uint64 {
	var b [8]byte
	v.fetch(a, b[:])
	return le.Uint64(b[:])
}

func (v *view) ptr(a uint64) uint64 {
	p := v.q(a)
	v.check(valid(p), ErrLayout)
	return p
}

func (v *view) u32(a uint64) uint32 {
	var b [4]byte
	v.fetch(a, b[:])
	return le.Uint32(b[:])
}

// Same reviewed UI state reference as the Steam stash reader. Validate one
// mapped PE32+ code section and one match, never search unrelated regions.
var anchor = []byte{0x48, 0x39, 0x2d, 0, 0, 0, 0, 0x0f, 0x85, 0, 0, 0, 0, 0xb9, 0, 0, 0, 0, 0xe8, 0, 0, 0, 0, 0x48, 0x8b, 0xf8, 0x48, 0x89, 0x44, 0x24, 0x50}

func (v *view) stateSlot(base, size uint64) uint64 {
	if !v.check(valid(base) && size >= 4096 && size <= top-base, ErrLayout) {
		return 0
	}
	var dos [64]byte
	if !v.fetch(base, dos[:]) {
		return 0
	}
	off := uint64(le.Uint32(dos[60:]))
	if !v.check(string(dos[:2]) == "MZ" && off >= 64 && off+24 < size, ErrLayout) {
		return 0
	}
	var pe [24]byte
	if !v.fetch(base+off, pe[:]) {
		return 0
	}
	n := uint64(le.Uint16(pe[6:]))
	first := off + 24 + uint64(le.Uint16(pe[20:]))
	if !v.check(string(pe[:4]) == "PE\x00\x00" && le.Uint16(pe[4:]) == 0x8664 && n > 0 && n <= 96 && first+40*n <= size, ErrLayout) {
		return 0
	}
	var start, length uint64
	for i := uint64(0); i < n; i++ {
		var section [40]byte
		if !v.fetch(base+first+40*i, section[:]) {
			return 0
		}
		if string(bytes.TrimRight(section[:8], "\x00")) != ".text" {
			continue
		}
		if !v.check(start == 0 && le.Uint32(section[36:])&0x20000000 != 0, ErrLayout) {
			return 0
		}
		start = uint64(le.Uint32(section[12:]))
		length = uint64(le.Uint32(section[8:]))
	}
	if !v.check(start >= 4096 && length >= uint64(len(anchor)) && length <= 300<<20 && start+length <= size, ErrLayout) {
		return 0
	}
	const block = 1 << 20
	buf := make([]byte, block+len(anchor)-1)
	var slot uint64
	for i := uint64(0); i < length; i += block {
		part := buf[:min(uint64(len(buf)), length-i)]
		addr := base + start + i
		if !v.fetch(addr, part) {
			return 0
		}
		for j := 0; j+len(anchor) <= len(part); {
			k := bytes.Index(part[j:], anchor[:3])
			if k < 0 {
				break
			}
			j += k
			if j+len(anchor) > len(part) {
				break
			}
			span := part[j : j+len(anchor)]
			if bytes.Equal(span[7:9], anchor[7:9]) && span[13] == anchor[13] && span[18] == anchor[18] && bytes.Equal(span[23:], anchor[23:]) {
				dest := uint64(int64(addr) + int64(j) + 7 + int64(int32(le.Uint32(span[3:]))))
				if !v.check(slot == 0 && valid(dest) && dest >= base && dest+8 <= base+size, ErrLayout) {
					return 0
				}
				slot = dest
			}
			j++
		}
	}
	v.check(slot != 0, ErrLayout)
	return slot
}

func (v *view) root(slot uint64) uint64 {
	game := v.ptr(slot)
	active := v.ptr(game + 16)
	state := v.ptr(active)
	return v.ptr(state + 0x308)
}
func (v *view) visible(node uint64) bool {
	return v.check(valid(node) && v.q(node+8) == node, ErrLayout) && v.u32(node+360)&2048 != 0
}
func (v *view) span(at uint64, limit int) (uint64, int) {
	var b [16]byte
	if !v.fetch(at, b[:]) {
		return 0, 0
	}
	start, end := le.Uint64(b[:]), le.Uint64(b[8:])
	if start == end {
		return 0, 0
	}
	if !v.check(valid(start) && valid(end) && end > start && end-start <= uint64(limit)*8, ErrLayout) {
		return 0, 0
	}
	return start, int((end - start) / 8)
}
func (v *view) child(node uint64, index int) uint64 {
	if !v.visible(node) {
		return 0
	}
	at, n := v.span(node+16, 1024)
	if index < 0 || index >= n {
		return 0
	}
	c := v.ptr(at + uint64(index*8))
	if !v.visible(c) {
		return 0
	}
	return c
}

type child struct {
	index int
	p     uint64
}

func (v *view) children(node uint64) []child {
	if !v.visible(node) {
		return nil
	}
	start, n := v.span(node+16, 576)
	var out []child
	for i := 0; i < n; i++ {
		c := v.ptr(start + uint64(i)*8)
		if v.visible(c) {
			out = append(out, child{i, c})
		}
		if v.err != nil {
			return nil
		}
	}
	return out
}

type box [4]int

func (v *view) box(node uint64) box {
	var b box
	for i, k := range []uint64{256, 260, 624, 628} {
		z := float64(math.Float32frombits(v.u32(node + k)))
		if !v.check(z >= -32768 && z <= 32768, ErrLayout) {
			return box{}
		}
		b[i] = int(math.Round(z))
	}
	return b
}
