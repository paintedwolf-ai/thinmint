package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// maker makes the values of a test and its subtests.
type maker struct {
	test       *graph.Test
	rejections []*graph.Unknown
	about      map[*graph.Value]about
	damaged    map[*graph.Value]declarationLoss
	cost       graph.Cost
	calls      int // how many functions the code is in
	budget     int // the work after which nothing more is read
}

// A possible read rules out proving that the value was overwritten unused.
func (m *maker) noteRead(v *graph.Value) {
	if v != nil {
		known := m.about[v]
		known.read = true
		m.about[v] = known
	}
}

// entered runs a function that the test calls, and notes what that took.
func (m *maker) entered(run func()) {
	before := m.cost.Work
	m.calls++
	run()
	m.calls--
	if m.calls == 0 {
		m.cost.Entered += m.cost.Work - before
	}
}

// atLimit notes a bound of the test, and returns its name.
func (m *maker) atLimit(name string) string {
	of := &m.test.Cost.Limits
	if i, found := slices.BinarySearch(*of, name); !found {
		*of = slices.Insert(*of, i, name)
	}
	return name
}

func spanOf(n syntax.Node) graph.Span {
	s := n.Span()
	return graph.Span{Path: n.Tree().Path(), Line: s.Line, Column: s.Column, Start: s.Start, End: s.End}
}

func (m *maker) keep(v *graph.Value) *graph.Value {
	m.cost.Work += valueCost + len(v.Deps)
	m.test.Values = append(m.test.Values, v)
	return v
}

// addDeps attaches late dependency edges to v and accounts for them in Work.
func (m *maker) addDeps(v *graph.Value, deps ...*graph.Value) {
	v.Deps = append(v.Deps, deps...)
	m.cost.Work += len(deps)
}

// made is a value of the source without inputs.
func (m *maker) made(n syntax.Node, kind string) *graph.Value {
	return m.keep(&graph.Value{Span: spanOf(n), Kind: kind, Raw: textOf(n)})
}

func textOf(n syntax.Node) string { return n.Tree().Source(n.Span()) }

// derived is a value that depends on others. Only a part that the source leaves
// out, or that is not reached, has no value.
func (m *maker) derived(n syntax.Node, kind string, from ...*graph.Value) *graph.Value {
	args := slices.DeleteFunc(slices.Clone(from), func(x *graph.Value) bool { return x == nil })
	v := &graph.Value{
		Span: spanOf(n),
		Kind: kind,
		Raw:  textOf(n),
		Args: args,
		Deps: slices.Clone(args),
	}
	// A leaf can still carry type arguments, a constructor or a receiver.
	// In those cases its name alone does not describe what was written.
	if len(from) == 0 {
		switch kind {
		case collectionKind:
			v.BareForm = n.Kind() == syntax.Collection && len(n.Parts()) == 0
		case "call":
			v.BareForm = n.Kind() == syntax.Call && n.Attr(syntax.AttrForm) == "plain" &&
				!n.Has(syntax.IsOptional) && n.One(syntax.PartCallee).Kind() == syntax.Name && len(n.Parts()) == 1
		}
	}
	if kind != "call" { // what a function makes of the environment is up to it
		v.Ambient = slices.ContainsFunc(v.Args, func(x *graph.Value) bool { return x.Ambient })
	}
	return m.keep(v)
}

func (m *maker) expression(at syntax.Node, name string, args ...*graph.Value) *graph.Value {
	v := m.derived(at, expressionKind, args...)
	v.Name = name
	return v
}

// literal makes the value of a literal. The facts write a text in quotes.
func (m *maker) literal(n syntax.Node, l syntax.LiteralValue) *graph.Value {
	// The coefficient alone would turn an imaginary literal into a real value.
	if l.Complete && l.Number == "imaginary" {
		l.Form, l.Value = "imaginary", textOf(n)
	}
	v := m.made(n, l.Form)
	v.Type = l.Form
	if !l.Complete {
		v.Unknown = true
		return v
	}
	v.Raw = l.Value
	switch l.Form {
	case "text":
		v.SetDecodedText(l.Value)
	case "null":
		if l.Value == "" {
			v.Raw = "null"
		}
	}
	m.about[v] = about{literal: &l, written: n.Kind() == syntax.Literal}
	return v
}
