package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// spread carries what other code may do to a value to all that it can reach.
type spread struct{ *state }

// mutated says that code may have changed any member of an object.
func (w spread) mutated(object *graph.Value) {
	object.Mutated = true
	w.test.HasWrites = true
	w.loseMembers(object, object, map[*graph.Value]bool{})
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
			w.loseAll(s.object, by)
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
func (w spread) given(v, by *graph.Value) {
	if v != nil && v.Kind == collectionKind && w.referenceCollection(v) == no {
		w.loseInside(v, by, map[*graph.Value]bool{})
		return
	}
	w.loseMembers(v, by, map[*graph.Value]bool{})
}

// loseMembers makes the members of an object unknown, and those of the objects
// it holds or leads to.
func (w spread) loseMembers(object, by *graph.Value, seen map[*graph.Value]bool) {
	if object == nil || seen[object] {
		return
	}
	w.loseInside(object, by, seen)
	w.loseAll(object, by)
	if s := w.about[object].address; s != nil && s.object != object {
		w.lose(s, by)
	}
	w.renew(object, by, nothing)
	w.loseInside(w.someOf[object], by, seen)
}

// loseInside does so for the objects that an object holds or leads to, but not
// for the object itself.
func (w spread) loseInside(object, by *graph.Value, seen map[*graph.Value]bool) {
	if object == nil || seen[object] {
		return
	}
	seen[object] = true
	for _, x := range w.heldBy(object) {
		w.loseMembers(x, by, seen)
	}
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
	return out
}

// holds says that the arguments of a value are parts of it.
func holds(v *graph.Value) bool {
	return v.Kind == collectionKind || v.Kind == pairKind || v.Kind == spreadKind || v.Kind == elementKind
}

// escape notes that other code received a value and may run the functions in
// it. It returns what those functions see, and loses what they write.
func (w spread) escape(v, by *graph.Value, seen map[*graph.Value]bool) []*graph.Value {
	return w.escapeWith(v, by, seen, map[*closure]bool{})
}

func (w spread) escapeWith(v, by *graph.Value, seen map[*graph.Value]bool, ran map[*closure]bool) []*graph.Value {
	if v == nil || seen[v] {
		return nil
	}
	seen[v] = true
	var out []*graph.Value
	if fn := w.about[v].runs; fn != nil {
		fn.escaped = true
		if !ran[fn] {
			ran[fn] = true
			captured := w.runsLater(fn, by)
			out = append(out, captured...)
			for _, x := range captured {
				out = append(out, w.escapeWith(x, by, seen, ran)...)
			}
		}
	}
	if s := w.about[v].address; s != nil {
		x := w.now.env.get(s)
		out = append(out, x)
		out = append(out, w.escapeWith(x, by, seen, ran)...)
	}
	if v.Origin != nil {
		if v.Origin.Returned != nil {
			out = append(out, w.escapeWith(v.Origin.Returned, by, seen, ran)...)
		}
		if v.Receiver != nil {
			out = append(out, w.escapeWith(v.Receiver, by, seen, ran)...)
		}
		for _, a := range v.Args {
			out = append(out, w.escapeWith(a, by, seen, ran)...)
		}
	}
	for _, x := range w.heldBy(v) {
		out = append(out, w.escapeWith(x, by, seen, ran)...)
	}
	return out
}

// inside lists what is held by one of the values, at any depth.
func (w spread) inside(values []*graph.Value) (out []*graph.Value) {
	seen := map[*graph.Value]bool{}
	for next := slices.Clone(values); len(next) > 0; {
		v := next[0]
		next = next[1:]
		if v == nil || seen[v] {
			continue
		}
		seen[v] = true
		held := w.heldBy(v)
		out, next = append(out, held...), append(next, held...)
	}
	return out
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
				w.loseInside(v, by, map[*graph.Value]bool{})
			case c.of == anArgument:
				w.given(v, by)
			default:
				w.loseMembers(v, by, map[*graph.Value]bool{})
			}
		}
	}
}
