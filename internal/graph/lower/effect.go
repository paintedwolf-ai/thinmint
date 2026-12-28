package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// spread carries what other code may do to a value to all that it can reach.
type spread struct{ *state }

// A write marks its target. A possible writer from a call only changes
// what can be read from that point on.
func (w *ways) markWrite(object *graph.Value) {
	object.Mutated = true
	w.test.HasWrites = true
	if base := w.viewBase(object); base != nil {
		base.Mutated = true
	}
}

// mutated says that code may have changed any member of an object.
func (w spread) mutated(object *graph.Value) {
	w.markWrite(object)
	w.mutation().loseMembers(object, object)
}

// lose makes what a slot holds unknown. It depends on what it was and on what
// may have written it.
func (w spread) lose(s *slot, by *graph.Value) {
	if s.ofLoss {
		switch {
		case s == w.outside:
			w.loseOutside(by)
		case s.wrote != nil:
			w.loseSame(s.wrote, by)
		default:
			w.mutation().loseAll(s.object, by)
		}
		return
	}
	if w.now.env.fieldOnly(s) {
		if s.fieldWrites.slot == nil {
			w.includeWrite(s.fieldWrites, s)
		}
		w.loseSame(s.fieldWrites, by)
		return
	}
	before := w.now.env.get(s)
	v := w.keep(&graph.Value{Span: by.Span, Kind: "id", Raw: s.title(), Unknown: true, ValueMutation: graph.ValueMutation{PossibleWriter: by.Origin}, Deps: []*graph.Value{by}})
	if before != nil {
		v.Type = before.Type
		w.addDeps(v, before)
	}
	v.Was = before
	w.set(s, v)
}

func (s *slot) title() string {
	if s.object != nil {
		return s.object.Raw + "." + s.member
	}
	return s.name.Name
}

// given says that a call may have changed what it was given. A structure that
// is copied only leads to what its fields hold.
func (w *mutation) given(v, by *graph.Value) {
	if v != nil && v.Kind == collectionKind && w.referenceCollection(v) == no {
		w.loseInside(v, by)
		return
	}
	w.loseMembers(v, by)
}

// A mutation walks into the values exposed to one write and back out
// through the literals that contain them. Neither walk spans a flow join.
type mutation struct {
	spread
	seen    map[*graph.Value]bool // present after visiting contents, true for the whole object
	backing map[*viewGroup]bool
	reached map[*graph.Value]holder
	absent  map[*graph.Value]bool
	root    *cells
	when    int
}

func (w spread) mutation() *mutation {
	return &mutation{spread: w, seen: map[*graph.Value]bool{}}
}

// doubtDouble marks a live double handle uncertain and records a possible
// clear boundary so pre-escape calls cannot remain proven interaction evidence.
func (w *mutation) doubtDouble(d *double, by *graph.Value) {
	if d == nil || d.absent(w.now) {
		return
	}
	w.cost.Work++
	stage{w.state}.doubted(d, by)
	if d.value == nil || w.test == nil {
		return
	}
	if w.standing.cleared == nil {
		w.standing.cleared = make(map[*graph.Value]boundary)
	}
	w.standing.cleared[d.value] = boundary{w.test, len(w.test.Operations)}
}

// loseMembers makes the members of an object unknown, and those of the objects
// it holds or leads to.
func (w *mutation) loseMembers(object, by *graph.Value) {
	if !w.loseHeld(object, by, true) {
		return
	}
	w.loseAll(object, by)
	if s := w.about[object].address; s != nil && s.object != object {
		w.lose(s, by)
	}
	w.renew(object, by, nothing)
	// An opaque call on a direct double or saved selection can configure,
	// restore, or clear it.
	w.doubtDouble(w.about[object].double, by)
	for _, d := range w.standing.selected[object] {
		w.doubtDouble(d, by)
		w.loseMembers(d.value, by)
	}
}

// A change inside an object need not replace any member. Views still
// share the contents of elements, even before an element is read.
func (w *mutation) loseInside(object, by *graph.Value) {
	if _, visited := w.seen[object]; object == nil || visited {
		return
	}
	// Check the live backing before an element write can renew it.
	w.nestedWrite(object, by, syntax.Node{})
	w.loseHeld(object, by, false)
	w.loseGroup(object, by)
}

func (w *mutation) loseHeld(object, by *graph.Value, whole bool) bool {
	full, visited := w.seen[object]
	if object == nil || full || visited && !whole || w.overBudget() {
		return false
	}
	w.seen[object] = whole
	if !visited {
		for _, x := range w.heldBy(object) {
			if w.overBudget() {
				return false
			}
			w.loseMembers(x, by)
		}
	}
	return true
}

// heldBy lists what can be reached from a value in one step.
func (w *state) heldBy(v *graph.Value) []*graph.Value {
	var out []*graph.Value
	if holds(v) {
		out = append(out, v.Args...)
	}
	if v.Kind == graph.JoinKind {
		out = append(out, v.Deps...) // it is one of them
	}
	if s := w.about[v].address; s != nil && s.object != v {
		out = append(out, w.now.env.get(s))
	}
	if x := w.about[v].stands; x != nil {
		out = append(out, x)
	}
	if g := w.about[v].given; g != nil && g.value != nil {
		out = append(out, g.value)
	}
	for _, s := range w.byObject[v] {
		if x := w.now.env.kept(s); x != nil {
			out = append(out, x)
		}
	}
	out = append(out, w.storedBy[v]...)
	for cur := w.storedPrev[v]; cur != nil; cur = w.storedPrev[cur] {
		w.cost.Work++
		if w.overBudget() {
			return out
		}
		out = append(out, w.storedBy[cur]...)
	}
	return out
}

// holds says that the arguments of a value are parts of it.
func holds(v *graph.Value) bool {
	return v.Kind == collectionKind || v.Kind == pairKind || v.Kind == spreadKind || v.Kind == elementKind
}

// A handoff tracks the closures other code can run. Only a caller reporting
// what that code reaches needs the captured values collected.
type handoff struct {
	spread
	by    *graph.Value
	seen  map[*graph.Value]bool
	ran   map[*closure]bool
	reach *[]*graph.Value
}

func (w spread) handoff(by *graph.Value, reach *[]*graph.Value) handoff {
	return handoff{w, by, map[*graph.Value]bool{}, map[*closure]bool{}, reach}
}

func (h handoff) run(fn *closure) {
	if h.ran[fn] {
		return
	}
	h.ran[fn] = true
	captured := h.runsLater(fn, h.by)
	if h.reach != nil {
		*h.reach = append(*h.reach, captured...)
	}
	for _, x := range captured {
		h.escape(x)
	}
}

func (h handoff) escape(v *graph.Value) {
	if v == nil || h.seen[v] || h.overBudget() {
		return
	}
	h.seen[v] = true
	if fn := h.about[v].runs; fn != nil {
		fn.escaped = true
		h.run(fn)
	}
	if s := h.about[v].address; s != nil {
		x := h.now.env.get(s)
		if h.reach != nil {
			*h.reach = append(*h.reach, x)
		}
		h.escape(x)
	}
	if v.Origin != nil {
		h.escape(v.Origin.Returned)
		h.escape(v.Receiver)
		for _, a := range v.Args {
			h.escape(a)
		}
	}
	for _, x := range h.heldBy(v) {
		h.escape(x)
	}
}

// inside lists what is held by one of the values, at any depth.
func (w spread) inside(values []*graph.Value) (out []*graph.Value) {
	w.walkHeld(values, func(v *graph.Value) []*graph.Value {
		held := w.heldBy(v)
		out = append(out, held...)
		return held
	})
	return out
}

// walkHeld visits each container once, including through cyclic storage.
func (w spread) walkHeld(values []*graph.Value, expand func(*graph.Value) []*graph.Value) {
	seen := map[*graph.Value]bool{}
	for next := slices.Clone(values); len(next) > 0; {
		if w.overBudget() {
			return
		}
		v := next[0]
		next = next[1:]
		if v == nil || seen[v] {
			continue
		}
		seen[v] = true
		next = append(next, expand(v)...)
	}
}

// runsLater loses what a function writes that other code may run at any time,
// and returns what it sees.
func (w spread) runsLater(fn *closure, by *graph.Value) []*graph.Value {
	if w.overBudget() {
		return nil
	}
	var out []*graph.Value
	// A bound method captures its receiver. A copy keeps its own fields
	// but can still write through references held in them.
	if self := fn.self; self != nil {
		if self.Kind == collectionKind && w.referenceCollection(self) == no {
			out = append(out, w.heldBy(self)...)
		} else {
			out = append(out, self)
		}
	}
	touch := w.Touches(fn.node)
	for _, b := range slices.Concat(touch.Captures, touch.Reads) {
		if s := w.slotFrom(fn.up, b); s != nil {
			out = append(out, w.now.env.get(s))
		}
	}
	for _, b := range touch.Writes {
		if functionAround(b.Scope) != fn.node {
			if s := w.slotFrom(fn.up, b); s != nil {
				w.lose(s, by)
			}
		}
	}
	return out
}

// done applies what a summary says that code changes. at finds the values that
// a change is about.
func (w spread) done(all []changing, by *graph.Value, at func(changing) []*graph.Value) {
	for _, c := range all {
		for _, v := range at(c) {
			switch {
			case v == nil:
			case c.inside:
				w.mutation().loseInside(v, by)
			case c.of == anArgument:
				w.mutation().given(v, by)
			default:
				w.mutation().loseMembers(v, by)
			}
		}
	}
}
