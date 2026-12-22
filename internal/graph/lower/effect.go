package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// mutated says that code may have changed any member of an object.
func (w *walker) mutated(object *graph.Value) {
	object.Killed = true
	w.test.HasWrites = true
	w.loseMembers(object, object, map[*graph.Value]bool{})
}

// lose makes what a slot holds unknown. It depends on what it was and on what
// may have written it.
func (w *walker) lose(s *slot, by *graph.Value) {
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
func (w *walker) loseMembers(object, by *graph.Value, seen map[*graph.Value]bool) {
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
func (w *walker) escape(v, by *graph.Value, depth int) []*graph.Value {
	if v == nil || depth > maxDepth {
		return nil
	}
	var out []*graph.Value
	if fn := w.about[v].runs; fn != nil {
		fn.escaped = true
		touch := w.Touches(fn.node)
		for _, b := range slices.Concat(touch.Captures, touch.Reads) {
			out = append(out, w.now.env.get(w.slotOf(b)))
		}
		for _, b := range touch.Writes {
			if functionAround(b.Scope) != fn.node {
				w.lose(w.slotOf(b), by)
			}
		}
	}
	if holds(v) {
		for _, a := range v.Args {
			out = append(out, w.escape(a, by, depth+1)...)
		}
	}
	return out
}
