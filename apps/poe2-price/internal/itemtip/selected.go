package itemtip

import (
	"errors"
	"math"
	"slices"
)

var (
	ErrNoSelection = errors.New("no selected gamepad item")
	ErrEmpty       = errors.New("empty gamepad cell")
	ErrAmbiguous   = errors.New("ambiguous gamepad selection")
	ErrNoTip       = errors.New("selected gamepad item has no bound tooltip")
)

// The selection highlight is a separate child of the gamepad grid. A
// previously hovered slot keeps its own tooltip, including its visible bit.
// Only a box paired with the independent highlight can be the current item.
type slotNode struct {
	p      uint64
	rect   box
	marker bool
}

type selection struct {
	root, grid, marker, owner, entity, tip uint64
	markerBox, ownerBox, tipBox            box
	surface                                string
}

type Panel struct {
	Identity
	Surface string
	Lines   []string
}

func sameExtent(a, b box) bool {
	for i, x := range a {
		if d := x - b[i]; d < -1 || d > 1 {
			return false
		}
	}
	return true
}

func cellRect(b box, height int) bool {
	if b[0] < -1 || b[1] < -1 || b[2] < 37 || b[2] > 158 || b[3] < 37 || b[3] > 314 || b[0]+b[2] > 935 || b[1]+b[3] > height+2 {
		return false
	}
	for _, x := range b {
		cell := float64(x) * 36 / 1400
		if math.Abs(cell-math.Round(cell)) >= 0.125 {
			return false
		}
	}
	return true
}

func match(nodes []slotNode) (marker, owner slotNode, err error) {
	for _, n := range nodes {
		if n.marker {
			if marker.p != 0 {
				return slotNode{}, slotNode{}, ErrAmbiguous
			}
			marker = n
		}
	}
	if marker.p == 0 {
		return marker, owner, ErrNoSelection
	}
	for _, n := range nodes {
		if !n.marker && sameExtent(marker.rect, n.rect) {
			if owner.p != 0 {
				return slotNode{}, slotNode{}, ErrAmbiguous
			}
			owner = n
		}
	}
	if owner.p == 0 {
		return marker, owner, ErrEmpty
	}
	return marker, owner, nil
}

func (v *view) walk(p uint64, path ...int) uint64 {
	for _, i := range path {
		if p == 0 {
			return 0
		}
		p = v.child(p, i)
	}
	return p
}

// The left grid keeps one child per open page, the right one contains the
// backpack. Inspect the highlight on both sides before following any card.
// A highlight over an empty cell must not reuse a tooltip on the other side.
type gridView struct {
	surface       string
	node          uint64
	marker, owner slotNode
}

func (v *view) gridFocus(grid uint64, surface string, height int) (gridView, error) {
	none := gridView{}
	if grid == 0 {
		return none, nil
	}
	dims := v.box(grid)
	if v.err != nil {
		return none, v.err
	}
	if dims[2] != 933 || dims[3] != height {
		return none, nil
	}
	nodes := []slotNode{}
	for _, k := range v.children(grid) {
		b := v.box(k.p)
		if v.err != nil {
			return none, v.err
		}
		if !cellRect(b, dims[3]) {
			continue
		}
		// The outline has layout flag 0x1000, no child labels, and its own
		// extent. Cached item nodes can also lack labels, notably in the bag.
		marker := v.u32(k.p+360)&0x1000 != 0 && len(v.children(k.p)) == 0
		nodes = append(nodes, slotNode{k.p, b, marker})
	}
	if v.err != nil {
		return none, v.err
	}
	marker, owner, err := match(nodes)
	if err == ErrNoSelection {
		return none, nil
	}
	if err != nil && err != ErrEmpty {
		return none, err
	}
	return gridView{surface, grid, marker, owner}, nil
}

func (v *view) selected(root uint64) (selection, error) {
	group := v.walk(root, 22, 2)
	pageRoot := v.walk(group, 0, 0, 0, 0, 1, 11)
	var stash uint64
	if pageRoot != 0 {
		pages := v.children(pageRoot)
		if v.err != nil {
			return selection{}, v.err
		}
		if len(pages) > 1 {
			return selection{}, ErrAmbiguous
		}
		if len(pages) == 1 {
			stash = v.walk(pages[0].p, 0, 0)
		}
	}
	bag := v.walk(group, 1, 0, 0, 0, 0, 2)
	if v.err != nil {
		return selection{}, v.err
	}
	left, err := v.gridFocus(stash, "stash", 933)
	if err != nil {
		return selection{}, err
	}
	right, err := v.gridFocus(bag, "inventory", 389)
	if err != nil {
		return selection{}, err
	}
	if left.node != 0 && right.node != 0 {
		return selection{}, ErrAmbiguous
	}
	active := left
	if active.node == 0 {
		active = right
	}
	if active.node == 0 {
		return selection{}, ErrNoSelection
	}
	grid, marker, owner := active.node, active.marker, active.owner
	if owner.p == 0 {
		return selection{}, ErrEmpty
	}
	entity := v.ptr(owner.p + 1248)
	// The vector contains records, not a packed pointer list. The first
	// field of the first record is the item card. Do not follow other fields.
	at, n := v.span(owner.p+288, 32)
	if v.err != nil {
		return selection{}, v.err
	}
	if n == 0 {
		return selection{}, ErrNoTip
	}
	tip := v.ptr(at)
	if !v.visible(tip) || v.q(tip+184) != owner.p {
		if v.err != nil {
			return selection{}, v.err
		}
		return selection{}, ErrNoTip
	}
	b := v.box(tip)
	if v.err != nil {
		return selection{}, v.err
	}
	if b[2] <= 0 || b[3] <= 0 {
		return selection{}, ErrNoTip
	}
	return selection{
		root: root, grid: grid, marker: marker.p, owner: owner.p, entity: entity, tip: tip,
		markerBox: marker.rect, ownerBox: owner.rect, tipBox: b, surface: active.surface,
	}, nil
}

func (v *view) observe(slot uint64) (Panel, error) {
	first, err := v.selected(v.root(slot))
	if err != nil {
		return Panel{}, err
	}
	id := v.identity(first.entity)
	lines := v.labels(first.tip)
	if v.err != nil {
		return Panel{}, v.err
	}
	if len(lines) == 0 {
		return Panel{}, ErrNoTip
	}
	if !slices.Equal(lines, v.labels(first.tip)) && v.err == nil {
		return Panel{}, ErrChanged
	}
	if v.err != nil {
		return Panel{}, v.err
	}
	last, err := v.selected(v.root(slot))
	if err != nil {
		return Panel{}, err
	}
	if last != first {
		return Panel{}, ErrChanged
	}
	lastID := v.identity(last.entity)
	if v.err != nil {
		return Panel{}, v.err
	}
	if id != lastID {
		return Panel{}, ErrChanged
	}
	if err := v.ctx.Err(); err != nil {
		return Panel{}, err
	}
	if !v.current() {
		return Panel{}, ErrFocus
	}
	return Panel{Identity: id, Surface: first.surface, Lines: lines}, nil
}
