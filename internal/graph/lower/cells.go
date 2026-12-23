package lower

import (
	"cmp"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// env is what the slots hold at a point. Two points share all that did not
// change between them, so a copy costs nothing and a change costs little,
// however much the test holds.
type env struct {
	root   *cells
	levels int // the levels of cells above the lowest
}

const (
	cellBits = 3
	cellsPer = 1 << cellBits
)

// cells is one node of the tree over the numbers of the slots. It is never
// changed once an env holds it. The lowest level has the values.
type cells struct {
	below  [cellsPer]*cells
	values *[cellsPer]cell
}

// cell is a slot that was set and what it holds.
type cell struct {
	slot  *slot
	value *graph.Value
}

// push returns a copy that can change on its own.
func (e *env) push() *env {
	Counts.Pushes.Add(1)
	c := *e
	return &c
}

// covers says that the tree has a place for a slot of this number.
func (e *env) covers(at int) bool { return at>>(cellBits*(e.levels+1)) == 0 }

func (e *env) get(s *slot) *graph.Value {
	if c := e.cell(s); c.slot != nil {
		return c.value
	}
	return s.first
}

// unset says that a variable is not declared yet at this point. Nothing on such
// a path can read it.
func (e *env) unset(s *slot) bool {
	return s.declared && s.first == nil && e.cell(s).slot == nil
}

func (e *env) cell(s *slot) cell {
	if !e.covers(s.at) {
		return cell{}
	}
	n := e.root
	for l := e.levels; n != nil && l > 0; l-- {
		n = n.below[s.at>>(cellBits*l)%cellsPer]
	}
	if n == nil {
		return cell{}
	}
	return n.values[s.at%cellsPer]
}

func (e *env) set(s *slot, v *graph.Value) {
	for !e.covers(s.at) {
		if e.root != nil {
			e.root = &cells{below: [cellsPer]*cells{e.root}}
		}
		e.levels++
	}
	e.root = e.root.with(s, v, e.levels)
}

// with returns a copy in which a slot holds a value.
func (n *cells) with(s *slot, v *graph.Value, level int) *cells {
	var out cells
	Counts.Copied.Add(1)
	if n != nil {
		out = *n
	}
	if level > 0 {
		i := s.at >> (cellBits * level) % cellsPer
		out.below[i] = out.below[i].with(s, v, level-1)
		return &out
	}
	values := [cellsPer]cell{}
	if out.values != nil {
		values = *out.values
	}
	values[s.at%cellsPer] = cell{s, v}
	out.values = &values
	return &out
}

// changedSlots lists the slots that hold something else in a flow than in base,
// and that something can still read, in the order of first use.
func changedSlots(base *env, flows []flow) []*slot {
	seen := map[*slot]bool{}
	var out []*slot
	for _, f := range flows {
		a, b := *base, *f.env
		for a.levels < b.levels {
			a = env{a.root.raised(), a.levels + 1}
		}
		for b.levels < a.levels {
			b = env{b.root.raised(), b.levels + 1}
		}
		b.root.differing(a.root, func(s *slot) {
			if !seen[s] && !s.over() {
				seen[s] = true
				out = append(out, s)
			}
		})
	}
	slices.SortFunc(out, func(a, b *slot) int { return cmp.Compare(a.at, b.at) })
	return out
}

// raised puts a level above.
func (n *cells) raised() *cells {
	if n == nil {
		return nil
	}
	return &cells{below: [cellsPer]*cells{n}}
}

// differing visits the slots that hold something else in o. Parts that both
// share are passed over.
func (n *cells) differing(o *cells, visit func(*slot)) {
	if n == o {
		return
	}
	var a, b cells
	if n != nil {
		a = *n
	}
	if o != nil {
		b = *o
	}
	for i := range a.below {
		a.below[i].differing(b.below[i], visit)
	}
	var x, y [cellsPer]cell
	if a.values != nil {
		x = *a.values
	}
	if b.values != nil {
		y = *b.values
	}
	for i := range x {
		if x[i] != y[i] {
			visit(cmp.Or(x[i].slot, y[i].slot))
		}
	}
}
