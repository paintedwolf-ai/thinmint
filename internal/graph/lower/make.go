package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// made is a value of the source without inputs.
func (w *state) made(n syntax.Node, kind string) *graph.Value {
	return w.keep(&graph.Value{Span: w.span(n), Kind: kind, Raw: w.text(n)})
}

func (w *state) text(n syntax.Node) string { return n.Tree().Source(n.Span()) }

// derived is a value that depends on others. A part without a value is left out.
func (w *state) derived(n syntax.Node, kind string, from ...*graph.Value) *graph.Value {
	v := w.made(n, kind)
	v.Args = slices.DeleteFunc(from, func(x *graph.Value) bool { return x == nil })
	v.Deps = slices.Clone(v.Args)
	return v
}

func (w *state) expression(at syntax.Node, name string, args ...*graph.Value) *graph.Value {
	v := w.derived(at, expressionKind, args...)
	v.Name = name
	return v
}

// literal makes the value of a literal. The facts write a text in quotes.
func (w *state) literal(n syntax.Node, l syntax.LiteralValue) *graph.Value {
	v := w.made(n, l.Form)
	v.Type = l.Form
	if !l.Complete {
		v.Unknown = true
		return v
	}
	v.Raw = l.Value
	switch l.Form {
	case "text":
		v.Raw = `"` + l.Value + `"`
	case "null":
		v.Raw = "null"
	}
	w.about[v] = about{literal: &l}
	return v
}

func (w *state) null(at syntax.Node) *graph.Value {
	return w.literal(at, syntax.LiteralValue{Form: "null", Complete: true})
}
