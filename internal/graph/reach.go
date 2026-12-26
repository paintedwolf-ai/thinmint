package graph

import "slices"

// maxReach bounds the values that one walk follows.
const maxReach = 4096

// reach answers for a number of unknowns which of them may have touched a value.
// It walks each unknown once. A single walk from a target then answers for
// every unknown. The answers hold while the values stay unchanged.
type reach struct {
	touched   map[*Value]bitset // the unknowns that reach a value for sure
	active    bitset            // the unknowns that reach anything
	uncertain bitset            // those whose own walk met an unknown value or the bound
	bounded   bitset
	n         int
}

// Touch says which unknowns of a reach touched one value.
type Touch struct{ reached, uncertain, bounded bitset }

type bitset []uint64

func (b bitset) has(i int) bool { return i/64 < len(b) && b[i/64]&(1<<(i%64)) != 0 }
func (b bitset) set(i int)      { b[i/64] |= 1 << (i % 64) }
func (b bitset) any() bool {
	return slices.ContainsFunc(b, func(word uint64) bool { return word != 0 })
}
func (b bitset) add(o bitset) {
	for i, word := range o {
		b[i] |= word
	}
}

// newReach walks what the unknowns reach.
func newReach(unknowns []*Unknown) *reach {
	r := &reach{touched: map[*Value]bitset{}, n: len(unknowns)}
	r.active, r.uncertain, r.bounded = r.bits(), r.bits(), r.bits()
	for i, u := range unknowns {
		if u == nil || (u.Extent != CallExtent && u.Extent != VariableExtent) || len(u.Reach) == 0 {
			continue
		}
		r.active.set(i)
		w := walk{building: r, index: i}
		for _, v := range u.Reach {
			w.from(v)
		}
		if w.unknown || w.bounded {
			r.uncertain.set(i)
		}
		if w.bounded {
			r.bounded.set(i)
		}
	}
	return r
}

func (r *reach) bits() bitset { return make(bitset, (r.n+63)/64) }

// At follows what a value comes from. An immutable literal is never reached.
func (r *reach) At(v *Value) Touch {
	if v == nil || literal(v) || !r.active.any() {
		return Touch{}
	}
	t := Touch{reached: r.bits(), uncertain: r.bits(), bounded: r.bits()}
	w := walk{seen: map[*Value]bool{}}
	w.from(v)
	for x := range w.seen {
		t.reached.add(r.touched[x])
	}
	t.uncertain.add(r.uncertain)
	t.bounded.add(r.bounded)
	if w.unknown || w.bounded {
		t.uncertain.add(r.active)
	}
	if w.bounded {
		t.bounded.add(r.active)
	}
	t.settle()
	return t
}

// settle lets a certain answer count over an open one.
func (t Touch) settle() {
	for i := range t.reached {
		t.uncertain[i] &^= t.reached[i]
		t.bounded[i] &^= t.reached[i]
	}
}

// Of returns what is known of one unknown: whether it touched the value, and if
// not, whether that is uncertain, and whether the bound is the reason.
func (t Touch) Of(i int) (reached, uncertain, bounded bool) {
	return t.reached.has(i), t.uncertain.has(i), t.bounded.has(i)
}

// Join says which unknowns touched one value or the other.
func (t Touch) Join(o Touch) Touch {
	if len(t.reached) == 0 {
		return o
	}
	if len(o.reached) == 0 {
		return t
	}
	out := Touch{reached: slices.Clone(t.reached), uncertain: slices.Clone(t.uncertain), bounded: slices.Clone(t.bounded)}
	out.reached.add(o.reached)
	out.uncertain.add(o.uncertain)
	out.bounded.add(o.bounded)
	out.settle()
	return out
}

// Any returns the same for all unknowns together.
func (t Touch) Any() (reached, uncertain bool) {
	reached = t.reached.any()
	return reached, !reached && t.uncertain.any()
}

// walked keeps what the unknowns of one test reach. It is immutable once built.
type walked struct {
	unknowns []*Unknown
	reached  *reach
}

func (w *walked) touch(v *Value) Touch {
	return w.reached.At(v)
}

// Settle says that these unknowns and the values of their test change no more, so
// what they reach is walked once for all who ask.
func Settle(unknowns []*Unknown) {
	if len(unknowns) == 0 {
		return
	}
	w := &walked{unknowns: slices.Clone(unknowns), reached: newReach(unknowns)}
	for i, u := range unknowns {
		if u != nil {
			u.walked, u.place = w, i
		}
	}
}

// walk collects the values that a value comes from.
type walk struct {
	seen             map[*Value]bool
	building         *reach
	index, count     int
	unknown, bounded bool
}

func (w *walk) from(v *Value) {
	if v == nil {
		return
	}
	// While building reach, the bit for this unknown is the visited set.
	// A target lookup uses private marks and never writes to the index.
	var marks bitset
	if w.building != nil {
		marks = w.building.touched[v]
		if marks.has(w.index) || literal(v) {
			return
		}
	} else if w.seen[v] {
		return
	}
	if w.count >= maxReach {
		w.bounded = true
		return
	}
	w.count++
	if w.building != nil {
		if marks == nil {
			marks = w.building.bits()
			w.building.touched[v] = marks
		}
		marks.set(w.index)
	} else {
		w.seen[v] = true
	}
	w.unknown = w.unknown || v.Unknown
	for _, d := range v.Deps {
		w.from(d)
	}
}

// ReachBatch reuses the walk for consecutive questions about one target
// and one settled set of unknowns. Each evaluator owns its own batch.
type ReachBatch struct {
	set    *walked
	target *Value
	touch  Touch
}

func (b *ReachBatch) Reaches(u *Unknown, v *Value) (reached, uncertain bool) {
	if u == nil || u.walked == nil {
		return u.Reaches(v)
	}
	if b.set != u.walked || b.target != v {
		b.set, b.target, b.touch = u.walked, v, u.walked.touch(v)
	}
	reached, uncertain, _ = b.touch.Of(u.place)
	return reached, uncertain
}

// ReachesDetail reports whether a call or variable unknown u may have touched v,
// distinguishing definite reach, inconclusive uncertainty (an unknown value in
// either backward walk), and the bound of a walk. Shared immutable literals never
// link unrelated values.
func (u *Unknown) ReachesDetail(v *Value) (reached, uncertain, bounded bool) {
	if u != nil && u.walked != nil {
		return u.walked.touch(v).Of(u.place)
	}
	return newReach([]*Unknown{u}).At(v).Of(0)
}

// Reaches is ReachesDetail without the bound.
func (u *Unknown) Reaches(v *Value) (reached, uncertain bool) {
	reached, uncertain, _ = u.ReachesDetail(v)
	return reached, uncertain
}

// ReachedState reports whether any call or variable unknown definitely reaches
// v, or whether that is uncertain.
func (t *Test) ReachedState(v *Value) (reached, uncertain bool) { return t.Touched(v).Any() }

// Touched says for each unknown of the test, by its place, whether it reaches v.
func (t *Test) Touched(v *Value) Touch {
	if len(t.Unknowns) == 0 {
		return Touch{}
	}
	if u := t.Unknowns[0]; u != nil && u.walked != nil && slices.Equal(u.walked.unknowns, t.Unknowns) {
		return u.walked.touch(v)
	}
	return newReach(t.Unknowns).At(v)
}
