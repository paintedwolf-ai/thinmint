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
		if s := w.liveSlotOf(b); s != nil {
			u.reach = append(u.reach, w.now.env.get(s))
		}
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
		if s := w.liveSlotOf(b); s != nil {
			spread{&w.state}.lose(s, v)
		}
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
	case syntax.Template:
		u.mayCheck, u.mayExit = u.mayCheck || n.One(syntax.PartTag).Valid(), true
	case syntax.Call:
		u.mayCheck, u.mayExit = true, true
	case syntax.Name, syntax.Literal, syntax.Block, syntax.Argument, syntax.Entry, syntax.Type, syntax.Lambda:
	default:
		u.mayExit = true
	}
	return u
}

// A tag receives the substitutions, but normalized parts do not preserve
// their argument positions. Evaluate the tag first, then each part once.
func (w *walker) tagged(n, tag syntax.Node) *graph.Value {
	var at writeLocation
	fn := evaluation{walker: w, target: &at}.valueAt(tag)
	if fn == nil || !w.now.live() {
		return nil
	}
	parts := w.all(n.All(syntax.PartParts))
	if !w.now.live() {
		return nil
	}
	reach := append(parts, fn)
	if at.object != nil {
		reach = append(reach, at.object)
	}
	return call{walker: w, at: n}.unresolved("a template tag", reach...)
}

// unresolved is a call without a row and without a function of the project. It
// may check, change or keep what it is given.
func (c call) unresolved(reason string, unbound ...*graph.Value) *graph.Value {
	v := c.operation()
	v.Origin.Unknown = true
	if len(unbound) > 0 {
		v.Origin.Roles = &graph.ArgumentRoles{Uncertain: true}
		c.addDeps(v, unbound...)
	}
	reach := append(c.values(), unbound...)
	for r := c.receiver; r != nil; r = r.Receiver {
		reach = append(reach, r)
		if r.Origin != nil {
			reach = append(reach, r.Origin.Arguments...)
		}
	}
	reach = c.reachable(v, reach)
	c.mayBeAnswered(v.Origin, reach)
	extent := graph.CallExtent
	if c.givesHandle() || slices.ContainsFunc(unbound, func(x *graph.Value) bool { return x.TestingHandle }) {
		extent = graph.DeclarationExtent
	}
	if gapReason, ok := takeUnfollowedCallGap(c.walker, c.at); ok {
		reason, extent = gapReason, graph.DeclarationExtent
	}
	c.unknown(unknown{reason: reason, at: c.at, extent: extent, call: v.Origin, reach: reach, mayCheck: true, mayExit: true})
	return v
}

// reachable is what a call that nothing describes can reach, and loses what it
// can change. That includes the functions that other code was given before.
func (c call) reachable(by *graph.Value, given []*graph.Value) []*graph.Value {
	w, arguments := spread{&c.state}, c.values()
	reach := slices.DeleteFunc(slices.Clone(given), func(v *graph.Value) bool { return v == nil })
	seen, ran := map[*graph.Value]bool{}, map[*closure]bool{}
	for _, x := range slices.Clone(reach) {
		reach = append(reach, w.escapeWith(x, by, seen, ran)...)
	}
	reach = append(reach, w.elsewhereWith(by, seen, ran)...)
	held := w.inside(reach)
	lost := map[*graph.Value]bool{}
	looked := map[*graph.Value]bool{}
	for _, x := range reach {
		if x == nil {
			continue
		}
		for _, d := range (stage{&c.state}).among(x, looked) {
			stage{&c.state}.doubted(d, by)
		}
		// A repeated root has the same passing mode in this call. Keep
		// recursive walks separate: a copy can also be reached by address.
		if lost[x] {
			continue
		}
		lost[x] = true
		if slices.Contains(arguments, x) {
			w.given(x, by)
		} else {
			w.loseMembers(x, by, map[*graph.Value]bool{})
		}
	}
	if len(c.standing.begun) == 0 {
		return append(reach, held...)
	}
	c.cost.Work += len(held) + len(c.standing.begun)
	for _, x := range held {
		if x != nil {
			looked[x] = true
		}
	}
	// Code given the object can consume an answer or restore the member.
	// Code given the installer can restore its active replacements together.
	for _, d := range c.standing.begun {
		if !looked[d.owner] && !looked[d.by] || d.absent(c.now) {
			continue
		}
		if is, sure := c.settled(c.now.env.get(d.at)); !sure || is == d.value {
			w.lose(d.at, by)
		}
	}
	return append(reach, held...)
}

// elsewhere loses what other code can change without being given it: what the
// functions that it was given before write, and what is global. It returns what
// those functions see.
func (w spread) elsewhere(by *graph.Value) (sees []*graph.Value) {
	return w.elsewhereWith(by, map[*graph.Value]bool{}, map[*closure]bool{})
}

func (w spread) elsewhereWith(by *graph.Value, seen map[*graph.Value]bool, ran map[*closure]bool) (sees []*graph.Value) {
	for _, fn := range w.closures {
		if fn.escaped && !ran[fn] {
			ran[fn] = true
			captured := w.runsLater(fn, by)
			sees = append(sees, captured...)
			for _, x := range captured {
				sees = append(sees, w.escapeWith(x, by, seen, ran)...)
			}
		}
	}
	w.loseOutside(by)
	return sees
}
