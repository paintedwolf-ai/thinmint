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
		return w.unread(n, "source that could not be read")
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
	for _, x := range slices.Clone(reach) {
		reach = append(reach, w.escape(x, by, map[*graph.Value]bool{})...)
	}
	reach = append(reach, w.elsewhere(by)...)
	held := w.inside(reach)
	looked := map[*graph.Value]bool{}
	for _, x := range reach {
		if x == nil {
			continue
		}
		for _, d := range (stage{&c.state}).among(x, looked) {
			stage{&c.state}.doubted(d, by)
		}
		if slices.Contains(arguments, x) {
			w.given(x, by)
		} else {
			w.loseMembers(x, by, map[*graph.Value]bool{})
		}
	}
	return append(reach, held...)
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
	sees = append(sees, w.common(by)...)
	w.loseOutside(by)
	return sees
}

// common loses the members that the test wrote of what the variables outside
// functions hold, where no double can stand. It returns what all code can see
// there. A member that is lost already has nothing more to lose.
func (w spread) common(by *graph.Value) (sees []*graph.Value) {
	for _, s := range slices.Clone(w.byFrame[w.globals]) {
		v := w.now.env.kept(s)
		if v == nil || s.stood > 0 {
			continue
		}
		if s.written > 0 {
			sees = append(sees, v)
		}
		for _, m := range slices.Clone(w.byObject[v]) {
			if x := w.now.env.kept(m); x != nil && m.written > 0 && m.stood == 0 && (!x.Unknown || w.about[x].was == nil) {
				sees = append(sees, x)
				w.lose(m, by)
			}
		}
	}
	return sees
}
