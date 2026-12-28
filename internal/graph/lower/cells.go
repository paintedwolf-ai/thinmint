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

// cell is a slot that was set, what it holds and since which point of the walk.
// The slot for the losses of an object has the last of them.
type cell struct {
	slot  *slot
	value *graph.Value
	at    int
	loss  *loss
}

// push returns a copy that can change on its own.
func (e *env) push() *env {
	c := *e
	return &c
}

// covers says that the tree has a place for a slot of this number.
func (e *env) covers(at int) bool { return at>>(cellBits*(e.levels+1)) == 0 }

func (e *env) fieldOnly(s *slot) bool {
	return s.fieldWrites != nil && s.first == nil && e.cell(s).slot == nil
}

// reachable follows existing aliases for a mutation. A field declaration
// read for the first time would only identify its writers, not an object
// with members to invalidate. An earlier read may have acquired members.
func (e *env) reachable(s *slot) *graph.Value {
	if !e.fieldOnly(s) {
		return e.get(s)
	}
	_, _, lost := e.last(s)
	if len(lost) == 0 {
		return nil
	}
	return lost[0].values[lostValue{slot: s}]
}

// get is what a slot holds. If code may have changed that, it now is an unknown
// value.
func (e *env) get(s *slot) *graph.Value {
	v, at, lost := e.last(s)
	// Reading the declaration exposes potential writers. Caching that read
	// as a stored value would force every following branch to merge it.
	if v == nil && s.fieldWrites != nil && len(lost) > 0 {
		return value(lost, s, nil, at)
	}
	if v == nil || len(lost) == 0 {
		return v
	}
	v = value(lost, s, v, at)
	e.set(s, v, lost[0].at)
	lost[0].ways.hold(holder{s, v}, v, 0)
	return v
}

// kept is what a slot holds if no code may have changed it, and nil otherwise.
func (e *env) kept(s *slot) *graph.Value {
	if v, _, lost := e.last(s); len(lost) == 0 {
		return v
	}
	return nil
}

// last is what a slot held last, since when, and what may have changed it after,
// the last first.
func (e *env) last(s *slot) (v *graph.Value, at int, lost []pending) {
	v, at = s.first, s.since
	if c := e.cell(s); c.slot != nil {
		v, at = c.value, c.at
	}
	add := func(of *slot) {
		if l := (pending{e.cell(of).loss, of}); l.loss != nil && l.at > at && l.reaches(s, at) {
			lost = append(lost, l)
		}
	}
	for o := s.also; o != nil; o = o.next {
		add(o.slot)
	}
	// Outside calls can affect a field only after this path has a value or a writer.
	if s.losses != nil && (s.fieldWrites == nil || v != nil || len(lost) > 0) {
		add(s.losses)
	}
	if len(lost) > 1 {
		slices.SortFunc(lost, func(a, b pending) int { return cmp.Compare(b.at, a.at) })
	}
	return v, at, lost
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

func (e *env) set(s *slot, v *graph.Value, at int) { e.write(cell{slot: s, value: v, at: at}) }

func (e *env) lose(s *slot, l *loss) {
	if l != nil {
		e.write(cell{slot: s, at: l.at, loss: l})
	}
}

func (e *env) write(c cell) {
	s := c.slot
	for !e.covers(s.at) {
		if e.root != nil {
			e.root = &cells{below: [cellsPer]*cells{e.root}}
		}
		e.levels++
	}
	e.root = e.root.with(c, e.levels)
}

// with returns a copy with one more cell.
func (n *cells) with(c cell, level int) *cells {
	var out cells
	if n != nil {
		out = *n
	}
	if level > 0 {
		i := c.slot.at >> (cellBits * level) % cellsPer
		out.below[i] = out.below[i].with(c, level-1)
		return &out
	}
	values := [cellsPer]cell{}
	if out.values != nil {
		values = *out.values
	}
	values[c.slot.at%cellsPer] = c
	out.values = &values
	return &out
}

// changedSlots lists the slots that hold something else in a flow than in base,
// and that something can still read, in the order of first use. What objects lost
// comes first, since what is set after it is known again.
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
	slices.SortFunc(out, func(a, b *slot) int {
		if a.ofLoss != b.ofLoss {
			if a.ofLoss {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.at, b.at)
	})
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
