package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// functions makes the values of functions and classes that a test declares.
type functions struct{ *walker }

// lambda is a function that is written as a value.
func (w functions) lambda(n syntax.Node) *graph.Value {
	v := w.made(n, functionKind)
	v.AlwaysTruthy = true
	c := &closure{node: n, up: w.frame, value: v}
	w.frame.share()
	if !n.Has(syntax.IsOwnSelf) {
		c.self = w.frame.self
	}
	w.about[v] = about{runs: c}
	w.closures = append(w.closures, c)
	if w.rules.ScopeDefaults == language.Around {
		for _, p := range n.All(syntax.PartParameters) {
			if d := p.One(syntax.PartDefault); d.Valid() {
				if c.defaults == nil {
					c.defaults = map[syntax.Node]*graph.Value{}
				}
				c.defaults[p] = w.value(d)
			}
		}
	}
	return v
}

// class reads a class that is declared inside a function. A static field gets
// its value there. Who calls the other members is not followed, so a check in one
// leaves the test open.
func (w functions) class(n syntax.Node) *graph.Value {
	put := w.annotated(n)
	for _, p := range []syntax.Part{syntax.PartBases, syntax.PartExtends} {
		w.all(n.All(p))
	}
	u := unknown{reason: "a class in the test", at: n, extent: graph.CallExtent}
	for _, m := range n.All(syntax.PartMembers) {
		may := false
		switch {
		case m.Kind() == syntax.Function:
			may = w.summary(m).acts != no
			if len(m.All(syntax.PartAnnotations)) > 0 {
				w.annotated(m)(w.lambda(m))
			}
		case m.Kind() == syntax.Field && m.Has(syntax.IsStatic):
			w.eval(m.One(syntax.PartValue))
		default:
			may = contents(m).mayCheck
		}
		u.mayCheck, u.mayExit = u.mayCheck || may, u.mayExit || may
	}
	v := w.made(n, "type")
	w.frame.share()
	touch := w.Touches(n)
	for _, b := range slices.Concat(touch.Reads, touch.Captures) {
		if x := w.now.env.get(w.slotOf(b)); x != nil {
			u.reach = append(u.reach, x)
			spread{&w.state}.escape(x, v, map[*graph.Value]bool{}) // the class can keep a function, or hand it on
		}
	}
	if u.mayCheck {
		w.unknown(u)
	}
	for _, b := range touch.Writes {
		if !within(b.Scope, n) {
			spread{&w.state}.lose(w.slotOf(b), v)
		}
	}
	return put(v)
}

// nested is a function declared inside another one.
func (w functions) nested(n syntax.Node) *graph.Value {
	put := w.annotated(n)
	v := w.lambda(n)
	w.about[v].runs.self = nil
	v = put(v)
	binder{w.walker}.bindName(n, v)
	return v
}

// annotated evaluates what stands on a function or class. Unmodeled decorators
// leave the decorated value opaque without symbolically entering them, while
// rows explicitly marked inert are skipped after evaluating any factory
// arguments.
func (w functions) annotated(n syntax.Node) func(*graph.Value) *graph.Value {
	var by []call
	if w.rules.NameReplaces == language.Yes {
		for _, a := range n.All(syntax.PartAnnotations) {
			value := a.One(syntax.PartValue)
			if !value.Valid() {
				by = append(by, call{walker: w.walker, at: a, arguments: w.given(a)})
				continue
			}
			named := value
			if value.Kind() == syntax.Call {
				named = value.One(syntax.PartCallee)
			}
			if r := w.Row(named); r != nil && r.Effect == "none" {
				if value.Kind() == syntax.Call {
					for _, arg := range value.All(syntax.PartArguments) {
						w.value(arg)
					}
				}
				continue
			}
			by = append(by, call{walker: w.walker, at: a, callee: w.eval(value)})
		}
	}
	return func(v *graph.Value) *graph.Value {
		for _, c := range slices.Backward(by) {
			c.arguments = append([]argument{{value: v}}, c.arguments...)
			reason := "an unmodeled decorator"
			if c.at.Kind() == syntax.Opaque {
				reason = c.at.Attr(syntax.AttrReason)
			}
			v = c.unresolved(reason)
		}
		return v
	}
}

// given evaluates what a class hands to the code that makes it.
func (w functions) given(a syntax.Node) (out []argument) {
	for _, x := range a.All(syntax.PartInside) {
		out = append(out, argument{x.Label(), x.Attr(syntax.AttrSpread) != "", w.value(x)})
	}
	return out
}
