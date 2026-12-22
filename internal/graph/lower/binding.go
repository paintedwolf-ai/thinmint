package lower

import (
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// binding gives values to its targets.
func (w *walker) binding(n syntax.Node) *graph.Value {
	targets := n.All(syntax.PartTargets)
	if n.Has(syntax.IsRemoves) {
		for _, t := range targets {
			w.remove(t)
		}
		return nil
	}
	if n.Attr(syntax.AttrOp) != "" {
		return w.compound(n, targets[0])
	}
	sources := n.All(syntax.PartValues)
	if len(sources) == 0 {
		return nil
	}
	values := make([]*graph.Value, len(sources))
	for i, s := range sources {
		values[i] = w.eval(s)
	}
	if n.Has(syntax.IsDelegated) {
		values = []*graph.Value{w.derived(n, "delegate", values...)}
		values[0].Unknown = true
	}
	if len(values) == len(targets) {
		for i, t := range targets {
			w.bind(t, values[i])
		}
	} else if len(values) == 1 {
		w.unpack(n, targets, values[0])
	}
	return values[len(values)-1]
}

func (w *walker) compound(n, target syntax.Node) *graph.Value {
	op := n.Ops()[0]
	before := w.eval(target)
	if before == nil {
		return nil
	}
	right := func() *graph.Value { return w.eval(n.All(syntax.PartValues)[0]) }
	var after *graph.Value
	switch op {
	case syntax.OpAnd, syntax.OpOr, syntax.OpCoalesce:
		after = w.shortCircuit(op, n, before, right)
	default:
		after = w.binary(n, op, before, right())
	}
	if after == nil {
		return nil
	}
	w.bind(target, after)
	if n.Attr(syntax.AttrGives) == "before" {
		return before
	}
	return after
}

func (w *walker) remove(t syntax.Node) {
	if t.Kind() != syntax.Member && t.Kind() != syntax.Index {
		return
	}
	o := w.eval(t.One(syntax.PartObject))
	if o == nil {
		return
	}
	w.all(t.All(syntax.PartKeys))
	w.mutated(o)
}

// bind stores a value in a place, or its parts in the places of a pattern.
func (w *walker) bind(t syntax.Node, v *graph.Value) {
	if v == nil {
		v = w.made(t, "id")
		v.Unknown = true
	}
	switch t.Kind() {
	case syntax.Name:
		w.bindName(t, v)
	case syntax.Parameter:
		w.bind(t.One(syntax.PartTarget), v)
	case syntax.Binding:
		for _, x := range t.All(syntax.PartTargets) {
			w.bind(x, v)
		}
	case syntax.Member:
		if o := w.eval(t.One(syntax.PartObject)); o != nil {
			w.write(o, t.One(syntax.PartName).Name(), v)
		}
	case syntax.Index:
		w.store(t, v)
	case syntax.Pattern:
		w.bindPattern(t, v)
	case syntax.Collection:
		w.unpack(t, t.All(syntax.PartEntries), v)
	case syntax.Entry:
		w.bind(t.One(syntax.PartValue), v)
	case syntax.OperatorNode:
		w.bindThrough(t, v)
	default:
		w.opaque(t)
	}
}

// bindThrough stores where a pointer leads.
func (w *walker) bindThrough(t syntax.Node, v *graph.Value) {
	p := w.eval(t.All(syntax.PartOperands)[0])
	if p == nil {
		return
	}
	if s := w.about[p].address; s != nil {
		w.set(s, v)
		return
	}
	w.write(p, "*", v)
}

func (w *walker) bindName(t syntax.Node, v *graph.Value) {
	if id := w.Identity(t); id.Binding != (resolve.Binding{}) {
		w.set(w.slotOf(id.Binding), v)
	}
}

// store writes an element. With a key that is not a literal it may be any.
func (w *walker) store(t syntax.Node, v *graph.Value) {
	object := w.eval(t.One(syntax.PartObject))
	keys := w.all(t.All(syntax.PartKeys))
	if object == nil {
		return
	}
	if name, ok := w.keyName(keys); ok {
		w.write(object, name, v)
		return
	}
	w.mutated(object)
}

// write stores a member. What is read from the object as a whole is no longer
// what it was.
func (w *walker) write(object *graph.Value, name string, v *graph.Value) {
	object.Killed = true
	w.test.HasWrites = true
	w.set(w.memberSlot(object, name), v)
}

func (w *walker) bindPattern(p syntax.Node, v *graph.Value) {
	switch p.Attr(syntax.AttrForm) {
	case "bind":
		if !w.compares(p) {
			w.bindName(p, v)
		}
		for _, x := range p.All(syntax.PartParts) {
			w.bind(x, v)
		}
	case "list":
		w.unpack(p, p.All(syntax.PartParts), v)
	case "record":
		for _, e := range p.All(syntax.PartParts) {
			w.bindEntry(e, v)
		}
	case "type", "all", "alternatives", "present":
		for _, x := range p.All(syntax.PartParts) {
			w.bind(x, v)
		}
	}
}

func (w *walker) bindEntry(e syntax.Node, v *graph.Value) {
	key := e.One(syntax.PartKey)
	if e.Attr(syntax.AttrSpread) != "" || !key.Valid() {
		w.bind(e.One(syntax.PartValue), w.derived(e, "member", v))
		return
	}
	name := key.Name()
	if key.Kind() == syntax.Literal {
		name = key.Literal().Value
	}
	w.bind(e.One(syntax.PartValue), w.memberOf(e, v, name))
}

// unpack gives each target the part of the value at its position.
func (w *walker) unpack(at syntax.Node, targets []syntax.Node, v *graph.Value) {
	if v == nil {
		v = w.made(at, "id")
		v.Unknown = true
	}
	items := w.items(v)
	if len(items) != len(targets) {
		w.fails("unpack", at)
	}
	exact := true // false after a rest element
	for i, t := range targets {
		if t.Kind() == syntax.Entry && t.Attr(syntax.AttrSpread) != "" {
			exact = false
		}
		var part *graph.Value
		switch {
		case exact && len(items) == len(targets):
			part = items[i]
		case exact:
			part = w.memberOf(t, v, "["+strconv.Itoa(i)+"]")
		default:
			part = w.derived(t, "member", v)
		}
		w.bind(t, part)
	}
}

// matches is the condition that a pattern accepts a value.
func (w *walker) matches(p syntax.Node, v *graph.Value) *graph.Value {
	parts := p.All(syntax.PartParts)
	switch p.Attr(syntax.AttrForm) {
	case "any":
		return w.always(p)
	case "bind":
		if w.compares(p) {
			return w.expression(p, "==", v, w.made(p, "id"))
		}
		if len(parts) == 0 {
			return w.always(p)
		}
		return w.matches(parts[0], v)
	case "value":
		return w.matchesValue(p, v)
	case "alternatives":
		var out *graph.Value
		for _, x := range parts {
			out = w.either(out, w.matches(x, v), p)
		}
		return out
	case "not":
		return w.expression(p, "!", w.matches(parts[0], v))
	case "present":
		return w.expression(p, "!=", v, w.null(p))
	}
	return w.expression(p, "matches", v)
}

func (w *walker) matchesValue(p syntax.Node, v *graph.Value) *graph.Value {
	value := w.eval(p.One(syntax.PartValue))
	if v == nil && value != nil {
		return value // without a subject, the pattern is a test
	}
	if value == nil {
		return w.expression(p, "matches", v)
	}
	op := syntax.OpEq
	if s := p.Attr(syntax.AttrOp); s != "" {
		op = syntax.Operator(s)
	}
	return w.expression(p, symbol(op), v, value)
}

// compares says that a bare name in a pattern is a constant and not a binding.
func (w *walker) compares(p syntax.Node) bool {
	if w.rules.PatternName != language.Constant {
		return false
	}
	id := w.Identity(p)
	return id.Outcome == resolve.External || id.Outcome == resolve.Definite && id.Decl != p
}

func (w *walker) always(at syntax.Node) *graph.Value {
	return w.literal(at, syntax.LiteralValue{Form: "bool", Value: "true", Complete: true})
}
