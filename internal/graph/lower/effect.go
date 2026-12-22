package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// mutated says that code may have changed any member of an object.
func (w *state) mutated(object *graph.Value) {
	object.Killed = true
	w.test.HasWrites = true
	w.loseMembers(object, object, map[*graph.Value]bool{})
}

// lose makes what a slot holds unknown. It depends on what it was and on what
// may have written it.
func (w *state) lose(s *slot, by *graph.Value) {
	before := w.now.env.get(s)
	v := w.keep(&graph.Value{Span: by.Span, Kind: "id", Raw: s.title(), Unknown: true, PossibleWriter: by.Origin, Deps: []*graph.Value{by}})
	if before != nil {
		v.Type = before.Type
		v.Deps = append(v.Deps, before)
	}
	w.set(s, v)
}

func (s *slot) title() string {
	if s.object != nil {
		return s.object.Raw + "." + s.member
	}
	return s.name.Name
}

// loseMembers makes the members of an object unknown, and those of the objects
// it holds.
func (w *state) loseMembers(object, by *graph.Value, seen map[*graph.Value]bool) {
	if object == nil || seen[object] {
		return
	}
	seen[object] = true
	for _, s := range slices.Clone(w.byObject[object]) {
		if held := w.now.env.get(s); held != nil {
			w.loseMembers(held, by, seen)
			w.lose(s, by)
		}
	}
	if holds(object) {
		for _, a := range object.Args {
			w.loseMembers(a, by, seen)
		}
	}
}

// holds says that the arguments of a value are parts of it.
func holds(v *graph.Value) bool {
	return v.Kind == collectionKind || v.Kind == pairKind || v.Kind == spreadKind
}

// escape notes that other code received a value and may run the functions in
// it. It returns what those functions see, and loses what they write.
func (w *state) escape(v, by *graph.Value, seen map[*graph.Value]bool) []*graph.Value {
	if v == nil || seen[v] {
		return nil
	}
	seen[v] = true
	var out []*graph.Value
	if fn := w.about[v].runs; fn != nil {
		fn.escaped = true
		out = w.runsLater(fn, by)
	}
	if holds(v) {
		for _, a := range v.Args {
			out = append(out, w.escape(a, by, seen)...)
		}
	}
	for _, s := range slices.Clone(w.byObject[v]) {
		out = append(out, w.escape(w.now.env.get(s), by, seen)...)
	}
	return out
}

// runsLater loses what a function writes that other code may run at any time,
// and returns what it sees.
func (w *state) runsLater(fn *closure, by *graph.Value) []*graph.Value {
	var out []*graph.Value
	touch := w.Touches(fn.node)
	for _, b := range slices.Concat(touch.Captures, touch.Reads) {
		out = append(out, w.now.env.get(w.slotOf(b)))
	}
	for _, b := range touch.Writes {
		if functionAround(b.Scope) != fn.node {
			w.lose(w.slotOf(b), by)
		}
	}
	return out
}
