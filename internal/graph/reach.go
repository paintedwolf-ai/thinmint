package graph

import (
	"slices"
	"sync"
)

// maxReach bounds the values that one walk follows.
const maxReach = 4096

// reach answers for a number of unknowns which of them may have touched a value.
// What each unknown reaches is walked once, and so is what a value comes from,
// however many unknowns there are. It holds for the values as they were when it was
// made, so it is for tests that are complete.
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
		w := walk{seen: map[*Value]bool{}, skip: literal}
		for _, v := range u.Reach {
			w.from(v)
		}
		for v := range w.seen {
			if r.touched[v] == nil {
				r.touched[v] = r.bits()
			}
			r.touched[v].set(i)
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

// walked keeps what the unknowns of one test reach. Several goroutines may ask.
type walked struct {
	mu       sync.Mutex
	unknowns []*Unknown
	reached  *reach // made when the first asks
	at       map[*Value]Touch
}

func (w *walked) touch(v *Value) Touch {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.reached == nil {
		w.reached, w.at = newReach(w.unknowns), map[*Value]Touch{}
	}
	t, ok := w.at[v]
	if !ok {
		t = w.reached.At(v)
		w.at[v] = t
	}
	return t
}

// Settle says that these unknowns and the values of their test change no more, so
// what they reach is walked once for all who ask.
func Settle(unknowns []*Unknown) {
	w := &walked{unknowns: slices.Clone(unknowns)}
	for i, u := range unknowns {
		if u != nil {
			u.walked, u.place = w, i
		}
	}
}

// walk collects the values that a value comes from.
type walk struct {
	seen             map[*Value]bool
	skip             func(*Value) bool
	unknown, bounded bool
}

func (w *walk) from(v *Value) {
	if v == nil || w.seen[v] || w.skip != nil && w.skip(v) {
		return
	}
	if len(w.seen) >= maxReach {
		w.bounded = true
		return
	}
	w.seen[v] = true
	w.unknown = w.unknown || v.Unknown
	for _, d := range v.Deps {
		w.from(d)
	}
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
