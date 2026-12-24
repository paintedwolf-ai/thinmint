package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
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
	u := unknown{reason: "a class in the test", at: n, extent: graph.CallExtent}
	for _, m := range n.All(syntax.PartMembers) {
		may := false
		switch {
		case m.Kind() == syntax.Function:
			may = w.summary(m).acts != no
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
		if s := w.liveSlotOf(b); s != nil {
			if x := w.now.env.get(s); x != nil {
				u.reach = append(u.reach, x)
				spread{&w.state}.escape(x, v, map[*graph.Value]bool{}) // the class can keep a function, or hand it on
			}
		}
	}
	if u.mayCheck {
		w.unknown(u)
	}
	for _, b := range touch.Writes {
		if !within(b.Scope, n) {
			if s := w.liveSlotOf(b); s != nil {
				spread{&w.state}.lose(s, v)
			}
		}
	}
	return v
}

// nested is a function declared inside another one.
func (w functions) nested(n syntax.Node) *graph.Value {
	v := w.lambda(n)
	w.about[v].runs.self = nil
	for _, a := range slices.Backward(n.All(syntax.PartAnnotations)) {
		v = w.annotated(a, v)
	}
	binder{w.walker}.bindName(n, v)
	return v
}

// annotated passes a function to its annotation, which may run or replace it. An
// annotation that is a type of the project only marks it.
func (w functions) annotated(a syntax.Node, v *graph.Value) *graph.Value {
	value := a.One(syntax.PartValue)
	if id := w.Identity(value); id.Outcome == resolve.Definite && id.Decl.Kind() == syntax.Class {
		return v
	}
	return call{walker: w.walker, at: a, callee: w.eval(value), arguments: []argument{{value: v}}}.perform()
}
