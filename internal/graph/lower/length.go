package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A function summary cannot assume the type of a future argument.
func builtinSizeLiteral(n syntax.Node) bool {
	return n.Valid() && (n.Kind() == syntax.Collection || n.Kind() == syntax.Literal && n.Literal().Form == "text")
}

// A mutation can change a collection's length without changing its type.
func (w *knowledge) builtinSizeReceiver(v *graph.Value) bool {
	if v == nil || v.Unknown {
		return false
	}
	if op := v.Origin; op != nil && !op.Unknown && op.Summary != nil && op.Summary.Complete && op.Returned != nil && !op.Returned.Unknown {
		v = op.Returned
	}
	if v.Kind == expressionKind && v.Name == "*" && len(v.Args) == 2 {
		_, _, ok := w.repetition(v.Args[0], v.Args[1])
		return ok
	}
	if v.Kind == "comprehension" {
		return v.Type == collectionKind || v.Type == "object"
	}
	l := w.about[v].literal
	return v.Kind == collectionKind || l != nil && l.Form == "text"
}

// lengthGuard limits a fresh binding to one specific guard. Nested statements
// and later conditions may have effects of their own.
type lengthGuard struct {
	test syntax.Node
	of   *graph.Value
}

func firstGuard(n syntax.Node, fresh *graph.Value) lengthGuard {
	if fresh != nil && n.Kind() == syntax.Branch && !n.One(syntax.PartSubject).Valid() {
		if arm := n.One(syntax.PartArms); arm.Valid() {
			return lengthGuard{arm.One(syntax.PartTest), fresh}
		}
	}
	return lengthGuard{}
}

// A bound method or escaped closure can change a collection without a
// visible write. Keep the literal only across simple local aliases.
func (w *walker) freshBinding(n syntax.Node, v, previous *graph.Value) *graph.Value {
	if !sequenceLiteral(v) || n.Kind() != syntax.Binding || w.frame.shared || w.frame == w.globals || n.Attr(syntax.AttrOp) != "" {
		return nil
	}
	to, from := n.All(syntax.PartTargets), n.All(syntax.PartValues)
	if len(to) != 1 || to[0].Kind() != syntax.Name || len(from) != 1 {
		return nil
	}
	if w.owner(w.Identity(to[0]).Binding) != w.frame {
		return nil
	}
	if from[0].Kind() == syntax.Collection && w.span(from[0]) == v.Span || from[0].Kind() == syntax.Name && v == previous {
		return v
	}
	return nil
}

// freshSize accepts an inline literal or the first comparison immediately
// after its binding. A short-circuit prefix can mutate it before the read.
func (t truths) freshSize(v *graph.Value) bool {
	of := v.SizeOf
	if v.SizeKind != graph.SizeStandard || v.Unknown || !sequenceLiteral(of) || of.Unknown || of.Mutated {
		return false
	}
	at := t.about[v].from
	if !at.Valid() || at.Kind() != syntax.Call {
		return false
	}
	args := at.All(syntax.PartArguments)
	if len(args) != 1 || args[0].Attr(syntax.AttrSpread) != "" {
		return false
	}
	arg := args[0].One(syntax.PartValue)
	if !arg.Valid() {
		return false
	}
	if arg.Kind() == syntax.Collection {
		return t.span(arg) == of.Span
	}
	if t.fresh.of != of || !t.fresh.test.Valid() || at.Parent() != t.fresh.test || arg.Kind() != syntax.Name {
		return false
	}
	callee := at.One(syntax.PartCallee)
	if !callee.Valid() || callee.Kind() != syntax.Name {
		return false
	}
	parts := t.fresh.test.All(syntax.PartOperands)
	return len(parts) == 2 && (parts[0] == at && parts[1].Kind() == syntax.Literal || parts[1] == at && parts[0].Kind() == syntax.Literal)
}
