package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// Reading a module needs its declarations, not every function body.
// Check the selected binding separately, after resolving the receiver.
func recordBindingLoss(w *state, v *graph.Value, id resolve.Identity) {
	if id.Outcome == resolve.Definite {
		recordDeclarationLoss(w, v, id.Decl)
	}
}

// Follow only alternatives that can supply the value. An unrelated
// field in the same literal does not affect a selected field.
func consumeDamage(w *state, v *graph.Value) {
	if w.damaged == nil || v == nil || w.speculative || !w.now.live() {
		return
	}
	todo := []*graph.Value{v}
	for len(todo) > 0 {
		part := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if part == nil || w.seenDamage[part] {
			continue
		}
		if at, ok := w.damaged[part]; ok {
			recordLoss(w, at)
		} else if part.Kind == graph.JoinKind {
			w.cost.Work += len(part.Deps)
			if w.overBudget() {
				return
			}
			for _, dep := range slices.Backward(part.Deps) {
				todo = append(todo, dep)
			}
		} else {
			continue
		}
		if w.seenDamage == nil {
			w.seenDamage = make(map[*graph.Value]bool)
		}
		w.seenDamage[part] = true
	}
}

func recordDeclarationLoss(w *state, v *graph.Value, root syntax.Node) {
	if !root.Valid() || !root.Tree().HasLoss() {
		return
	}
	if p := root.Parent(); p.Valid() && p.Kind() == syntax.Binding {
		root = p
	}
	var loss syntax.Node
	if root.Kind() == syntax.Module {
		loss = root.Tree().ModuleLoss()
	} else {
		loss = firstLoss(root)
	}
	if loss.Valid() {
		v.Unknown = true
		if w.damaged == nil {
			w.damaged = make(map[*graph.Value]syntax.Node)
		}
		w.damaged[v] = loss
		consumeDamage(w, v)
	}
}

// A dynamic key or an opaque consumer may select any of the module's exports.
func wholeModuleLoss(w *state, object *graph.Value) {
	owner := w.about[object].namespace()
	if owner != nil && owner.Outcome == resolve.Definite && owner.Decl.Kind() == syntax.Module &&
		owner.Decl.Tree().HasLoss() && !w.test.ParseLoss() {
		recordLoss(w, firstLoss(owner.Decl))
	}
}

// wholeModuleLossInside propagates whole-module parse loss for module
// namespaces passed directly or held inside containers/joins handed to an
// opaque call, bounded by the lowering work budget.
func wholeModuleLossInside(w spread, values []*graph.Value) {
	if len(values) == 0 || w.test.ParseLoss() || w.overBudget() {
		return
	}
	for _, x := range values {
		wholeModuleLoss(w.state, x)
	}
	if w.test.ParseLoss() || w.overBudget() {
		return
	}
	held := w.inside(values)
	w.cost.Work += len(held)
	for _, x := range held {
		if w.overBudget() || w.test.ParseLoss() {
			break
		}
		wholeModuleLoss(w.state, x)
	}
}

func recordLoss(w *state, at syntax.Node) {
	w.test.Lose()
	w.unknown(unknown{reason: "source that could not be read", at: at, extent: graph.DeclarationExtent})
}

func firstLoss(n syntax.Node) syntax.Node {
	if n.Kind() == syntax.Loss {
		return n
	}
	for _, child := range n.Children() {
		if loss := firstLoss(child); loss.Valid() {
			return loss
		}
	}
	return syntax.Node{}
}

// opaque reads source that has no model, by the names and calls inside it.
func (w *walker) opaque(n syntax.Node) *graph.Value {
	if n.Kind() == syntax.Loss {
		w.test.Lose()
		return w.unread(n, "source that could not be read")
	}
	return w.unread(n, n.Attr(syntax.AttrReason))
}

func (w *walker) unread(n syntax.Node, reason string) *graph.Value {
	u := contents(n)
	u.reason, u.at, u.extent = reason, n, graph.VariableExtent
	switch {
	case u.jumps:
		u.extent = graph.ConstructExtent
	case u.mayCheck:
		u.extent = graph.CallExtent
	}
	return u.value(w)
}

// value preserves the reads and writes of an unmodeled expression. Its
// caller decides whether checks and exits belong to the test.
func (u unknown) value(w *walker) *graph.Value {
	n := u.at
	touch := w.Touches(n)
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
	v := w.derived(n, "opaque", slices.Clone(u.reach)...)
	v.Unknown = true
	w.unknown(u)
	for _, write := range touch.Writes {
		b := write.Binding()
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
func (c call) tagged(tag syntax.Node) *graph.Value {
	var at writeLocation
	fn := evaluation{walker: c.walker, target: &at}.valueAt(tag)
	if fn == nil || !c.now.live() {
		return nil
	}
	parts := c.all(c.at.All(syntax.PartParts))
	if !c.now.live() {
		return nil
	}
	reach := append(parts, fn)
	if at.object != nil {
		reach = append(reach, at.object)
	}
	return c.unresolved("a template tag", reach...)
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
	h := w.handoff(by, &reach)
	for _, x := range reach {
		h.escape(x)
	}
	h.elsewhere()
	held := w.inside(reach)
	wholeModuleLossInside(w, arguments)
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
			w.mutation().given(x, by)
		} else {
			w.mutation().loseMembers(x, by)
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
	// Separate imports can hold the same namespace. A re-export can
	// expose a different namespace from the one that owns the binding.
	namespace := func(v *graph.Value) resolve.Binding {
		if id := c.about[v].namespace(); id != nil {
			if id.Decl.Valid() {
				return resolve.Binding{Scope: id.Decl}
			}
			return resolve.Binding{Module: id.FullName()}
		}
		return resolve.Binding{}
	}
	reached := map[resolve.Binding]bool{}
	c.cost.Work += len(looked)
	for v := range looked {
		if b := namespace(v); b != (resolve.Binding{}) {
			reached[b] = true
		}
	}
	// Code given the object can consume an answer or restore the member.
	// Code given the installer can restore its active replacements together.
	m := w.mutation()
	for _, d := range c.standing.begun {
		b := d.at.name
		b.Name = ""
		exposed := looked[d.owner] || looked[d.by] || reached[b] || reached[namespace(d.owner)]
		if !exposed || d.absent(c.now) {
			continue
		}
		if is, sure := c.settled(c.now.env.get(d.at)); !sure || is == d.value || is.Unknown {
			w.lose(d.at, by)
			m.loseMembers(d.value, by)
		}
	}
	return append(reach, held...)
}

// elsewhere loses what escaped functions and global writes can change
// without the caller handing anything else over.
func (h handoff) elsewhere() {
	for _, fn := range h.closures {
		if fn.escaped {
			h.run(fn)
		}
	}
	h.loseOutside(h.by)
}
