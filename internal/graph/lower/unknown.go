package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// opaque reads source that has no model, by the names and calls inside it.
func (w *walker) opaque(n syntax.Node) *graph.Value {
	if n.Kind() == syntax.Loss {
		w.test.Lose()
	}
	return w.unread(n, n.Attr(syntax.AttrReason))
}

func (w *walker) unread(n syntax.Node, reason string) *graph.Value {
	touch := w.Touches(n)
	u := contents(n)
	u.reason, u.at, u.extent = reason, n, graph.VariableExtent
	for _, b := range slices.Concat(touch.Reads, touch.Captures) {
		u.reach = append(u.reach, w.now.env.get(w.slotOf(b)))
	}
	if !touch.Complete {
		for _, s := range w.variables() {
			u.reach = append(u.reach, w.now.env.get(s))
		}
	}
	switch {
	case u.jumps:
		u.extent = graph.ConstructExtent
	case u.mayCheck:
		u.extent = graph.CallExtent
	}
	v := w.derived(n, "opaque", slices.Clone(u.reach)...)
	v.Unknown = true
	w.unknown(u)
	for _, b := range touch.Writes {
		spread{&w.state}.lose(w.slotOf(b), v)
	}
	if !touch.Complete {
		for _, s := range w.variables() {
			spread{&w.state}.lose(s, v)
		}
	}
	return v
}

// contents says what source without a model could do, from what is inside it.
func contents(n syntax.Node) (u unknown) {
	for _, c := range n.Children() {
		in := contents(c)
		u.mayCheck, u.mayExit, u.jumps = u.mayCheck || in.mayCheck, u.mayExit || in.mayExit, u.jumps || in.jumps
	}
	switch n.Kind() {
	case syntax.Opaque, syntax.Loss:
		if !n.Has(syntax.IsComplete) {
			return unknown{mayCheck: true, mayExit: true, jumps: true}
		}
		u.jumps = u.jumps || n.Has(syntax.IsJumps)
		u.mayExit = u.mayExit || u.jumps
	case syntax.Exit:
		u.mayExit, u.jumps = true, true
	case syntax.Call:
		u.mayCheck, u.mayExit = true, true
	case syntax.Name, syntax.Literal, syntax.Block, syntax.Argument, syntax.Entry, syntax.Type, syntax.Lambda:
	default:
		u.mayExit = true
	}
	return u
}

// unresolved is a call without a row and without a function of the project. It
// may check, change or keep what it is given.
func (c call) unresolved(reason string) *graph.Value {
	v := c.operation()
	v.Origin.Unknown = true
	reach := c.values()
	for r := c.receiver; r != nil; r = r.Receiver {
		reach = append(reach, r)
		if r.Origin != nil {
			reach = append(reach, r.Origin.Arguments...)
		}
	}
	reach = c.reachable(v, reach)
	c.mayBeAnswered(v.Origin, reach)
	c.unknown(unknown{reason: reason, at: c.at, extent: graph.CallExtent, call: v.Origin, reach: reach, mayCheck: true, mayExit: true})
	return v
}

// reachable is what a call that nothing describes can reach, and loses what it
// can change. That includes the functions that other code was given before.
func (c call) reachable(by *graph.Value, given []*graph.Value) []*graph.Value {
	w, arguments := spread{&c.state}, c.values()
	reach := slices.DeleteFunc(slices.Clone(given), func(v *graph.Value) bool { return v == nil })
	from := slices.Clone(reach)
	for _, s := range w.shared() {
		from = append(from, w.now.env.kept(s))
	}
	sees := w.results(from)
	for _, x := range slices.Clone(reach) {
		reach = append(reach, w.escape(x, by, map[*graph.Value]bool{})...)
	}
	reach = append(reach, w.elsewhere(by)...)
	for _, x := range reach {
		if x == nil {
			continue
		}
		for _, d := range (stage{&c.state}).among(x) {
			stage{&c.state}.doubted(d, by)
		}
		if slices.Contains(arguments, x) {
			w.given(x, by)
		} else {
			w.loseMembers(x, by, map[*graph.Value]bool{})
		}
	}
	return append(reach, sees...)
}

// shared lists the places that the test wrote and that all code can see: the
// variables outside functions, and the members of what those hold.
func (w *state) shared() (out []*slot) {
	for _, s := range w.byFrame[w.globals] {
		switch {
		case len(w.standing.in[s]) > 0:
		case s.written:
			out = append(out, s)
		default:
			for _, m := range w.byObject[w.now.env.kept(s)] {
				if m.written && len(w.standing.in[m]) == 0 {
					out = append(out, m)
				}
			}
		}
	}
	return out
}

// results lists what code can come to from some values and that was worked out,
// such as the result of a call that a member holds. Code that nothing describes
// may check it there, whether or not the test looks at it again.
func (w *state) results(from []*graph.Value) (out []*graph.Value) {
	seen := map[*graph.Value]bool{nil: true}
	for todo := from; len(todo) > 0; {
		v := todo[0]
		todo = todo[1:]
		if seen[v] {
			continue
		}
		seen[v] = true
		if !holds(v) && w.about[v].was == nil && (v.Origin != nil || len(v.Deps) > 0) {
			out = append(out, v)
		}
		todo = append(slices.Clip(todo), w.heldBy(v)...)
	}
	return out
}

// elsewhere loses what other code can change without being given it: what the
// functions that it was given before write, and what is global. It returns what
// those functions see.
func (w spread) elsewhere(by *graph.Value) (sees []*graph.Value) {
	for _, fn := range w.closures {
		if fn.escaped {
			sees = append(sees, w.runsLater(fn, by)...)
		}
	}
	for _, s := range w.shared() {
		if w.now.env.get(s) != nil {
			w.lose(s, by)
		}
	}
	return sees
}
