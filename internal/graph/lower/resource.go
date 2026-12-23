package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// resource opens its items in order, runs the body, and closes them on every
// way out. An item can also keep a failure from going further.
func (w *walker) resource(n syntax.Node, items []syntax.Node) *graph.Value {
	if len(items) == 0 {
		return w.eval(n.One(syntax.PartBody))
	}
	base, result := w.fork(), w.temporary()
	rest := func() { w.set(result, w.resource(n, items[1:])) }
	if around := w.opens(items[0]); around != nil {
		around(rest)
		return w.now.env.get(result)
	}
	v, source := w.run(items[0]), items[0]
	if w.about[v].later != nil {
		// The name gets what the function hands over, and not the object that waits.
		given := w.derived(items[0], "opened", v)
		given.Unknown = true
		binder{w}.bindTo(items[0], given)
	}
	if values := source.All(syntax.PartValues); len(values) == 1 {
		source = values[0]
	}
	if made := (stage{&w.state}).among(v, map[*graph.Value]bool{}); len(made) > 0 {
		if one := w.about[v].double; one != nil {
			binder{w}.bindTo(items[0], one.value)
		}
		w.around(n, made, func() {
			for _, d := range made {
				if w.about[v].double == nil {
					stage{&w.state}.doubted(d, v) // which one it is depends on the path
				}
			}
			rest()
		})
		return w.now.env.get(result)
	}
	m := managed{w, source, v, resources{w}.methodOf(v, w.rules.MemberEnter), resources{w}.methodOf(v, w.rules.MemberExit)}
	if m.enter.Valid() {
		if in := m.entered(); in != nil {
			known := w.about[v]
			known.read = true // by the method
			w.about[v] = known
			binder{w}.bindTo(items[0], in)
		}
	}
	out := w.watch(n, rest)
	thrown := map[*graph.Exit]bool{}
	for _, l := range out {
		thrown[l.exit] = l.thrown()
	}
	if m.exit.Valid() {
		out = w.exits(func() { w.cleanup(base, out, func() { m.runs(m.exit) }) })
	}
	ended, open := []flow{w.now}, false
	for _, l := range out {
		keeps := no
		if thrown[l.exit] {
			keeps = m.keeps(n)
		}
		if keeps != no {
			f := w.swallow(l, yes)
			if keeps == perhaps {
				f, open = f.doubtful().doubted(), true
			}
			ended = append(ended, f)
		}
		if keeps != yes {
			w.out = append(w.out, l.unless(keeps))
		}
	}
	w.now = w.join(base, ended...)
	if open {
		w.tell(unknown{reason: "a resource that may keep a failure from leaving its block", at: items[0], extent: graph.VariableExtent, ofPath: true})
	}
	return w.now.env.get(result)
}

// managed is an item of a resource, with what the language calls when it is
// opened and closed.
type managed struct {
	*walker
	at          syntax.Node
	value       *graph.Value
	enter, exit syntax.Node
}

// runs calls one of the two methods.
func (m managed) runs(fn syntax.Node) *graph.Value {
	c := call{walker: m.walker, at: m.at}
	for range fn.All(syntax.PartParameters)[min(1, len(fn.All(syntax.PartParameters))):] {
		v := m.made(m.at, "id") // what the block failed with, or nothing
		v.Unknown = true
		c.arguments = append(c.arguments, argument{value: v})
	}
	v := c.apply(&closure{node: fn, up: m.globals, self: m.value})
	if s := m.summary(fn); v != nil && (len(s.changes) > 0 || s.hides) {
		spread{&m.state}.loseMembers(m.value, v, map[*graph.Value]bool{})
	}
	return v
}

// entered is what the block gets, or nil if that is the item itself.
func (m managed) entered() *graph.Value {
	v := m.runs(m.enter)
	last, _ := straight(m.enter, true)
	if p := m.enter.All(syntax.PartParameters); last.Valid() && last.Kind() == syntax.Name && len(p) > 0 && m.Identity(last).Decl == p[0] {
		return nil
	}
	return v
}

// keeps says whether a failure in the block goes no further. What a row
// describes as a state for a while keeps none.
func (m managed) keeps(n syntax.Node) verdict {
	switch {
	case m.rules.MemberExit == "":
		return no
	case m.value == nil || n.Has(syntax.IsAsync):
		return perhaps
	case m.value.Origin != nil && m.value.Origin.MockSetup && !m.value.Double || m.about[m.value].resource:
		return no
	case !m.exit.Valid() || m.summary(m.exit).generates:
		return perhaps
	}
	return resources{m.walker}.answersTrue(m.exit)
}

// resources reads the methods of what a resource opens.
type resources struct{ *walker }

// methodOf is the function that a member of an object of the project runs, if
// that is known.
func (w resources) methodOf(v *graph.Value, name string) syntax.Node {
	if v == nil || name == "" {
		return syntax.Node{}
	}
	of := w.about[v].instance
	if of == nil || of.Outcome != resolve.Definite || of.Decl.Kind() != syntax.Class {
		return syntax.Node{}
	}
	m := w.Named(*of, name)
	if m.Outcome != resolve.Definite || m.Decl.Kind() != syntax.Function || len(m.Decl.All(syntax.PartAnnotations)) > 0 {
		return syntax.Node{}
	}
	return m.Decl
}

// answersTrue says whether a function returns a true value, by what its returns
// have written.
func (w resources) answersTrue(fn syntax.Node) verdict {
	last, _ := straight(fn, true)
	is, not := false, !last.Valid() || last.Parent().Kind() != syntax.Exit
	var visit func(n syntax.Node) bool
	visit = func(n syntax.Node) bool {
		switch n.Kind() {
		case syntax.Function, syntax.Lambda, syntax.Class:
			return true
		case syntax.Opaque, syntax.Loss:
			return false
		case syntax.Exit:
			if n.Attr(syntax.AttrForm) != byReturn {
				break
			}
			value := n.One(syntax.PartValue)
			if !value.Valid() {
				not = true
				return true
			}
			if value.Kind() != syntax.Literal {
				return false
			}
			truth, known := truthOf(value.Literal(), w.rules.ValueFalsy)
			if !known {
				return false
			}
			is, not = is || truth, not || !truth
			return true
		}
		return !slices.ContainsFunc(n.Children(), func(c syntax.Node) bool { return !visit(c) })
	}
	switch known := visit(fn.One(syntax.PartBody)); {
	case known && !is:
		return no
	case known && !not:
		return yes
	}
	return perhaps
}
