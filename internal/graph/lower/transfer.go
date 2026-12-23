package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// place is where the walk is in the source, for exits to find what they leave.
type place struct {
	frame   *frame
	targets []*target
	block   *target   // the innermost block that something is deferred to
	chains  []*target // access chains that null can end
}

// exit leaves the function, loop or handler that the source says.
func (w *walker) exit(n syntax.Node) *graph.Value {
	before := len(w.out)
	value := w.eval(n.One(syntax.PartValue))
	w.eval(n.One(syntax.PartCause))
	by := n.Attr(syntax.AttrForm)
	switch by {
	case byReturn:
		w.leave(leaving{by: by, to: w.returnsFrom(n.Attr(syntax.AttrLeaves)), value: value}, n)
	case byThrow:
		w.throw(n, value, before)
	default:
		to := w.jumpsTo(n.Label(), by)
		if to == nil {
			w.unknown(unknown{reason: "an exit without a target", at: n, extent: graph.ConstructExtent, jumps: true})
			return nil
		}
		w.leave(leaving{by: by, to: to}, n)
	}
	return nil
}

// returnsFrom is the function that a return leaves. Some lambdas return from
// the function around them.
func (p place) returnsFrom(leaves string) *target {
	f := p.frame
	for leaves != "lambda" && f.up != nil && f.up.target != nil && f.function.Attr(syntax.AttrReturns) == "enclosing" {
		f = f.up
	}
	return f.target
}

func (p place) jumpsTo(label, by string) *target {
	for i := len(p.targets) - 1; i >= 0; i-- {
		t := p.targets[i]
		if label != "" {
			if t.node.Label() == label {
				return p.labeled(i)
			}
			continue
		}
		if t.continues || t.breaks && by == byBreak {
			return t
		}
	}
	return nil
}

// labeled is the loop or branch that is all a labeled block holds, or the block.
func (p place) labeled(i int) *target {
	t := p.targets[i]
	if t.node.Kind() == syntax.Block && i+1 < len(p.targets) && len(t.node.All(syntax.PartItems)) == 1 {
		if inner := p.targets[i+1]; inner.node.Parent() == t.node {
			return inner
		}
	}
	return t
}

// throw raises a value, or without one what the handler around it caught. The
// code that made the value starts at an index of the ways out.
func (w *walker) throw(n syntax.Node, value *graph.Value, made int) {
	l := leaving{by: byThrow, value: value, failure: failure{unknown: true}}
	of := value // what a call gave is what its function made
	for of != nil && of.Origin != nil && of.Origin.Returned != nil {
		of = of.Origin.Returned
	}
	source := n.One(syntax.PartValue)
	switch {
	case !source.Valid():
		if w.handling != nil {
			l.failure = *w.handling
			l.rethrow = true
		}
	case of != nil && w.about[of].failure != nil:
		l.failure = *w.about[of].failure
		if w.handling != nil && w.handling.value != nil && of == w.handling.value {
			l.rethrow = true
		}
	default:
		var arguments []syntax.Node
		if source.Kind() == syntax.Call {
			source, arguments = source.One(syntax.PartCallee), source.All(syntax.PartArguments)
		}
		if id := w.Identity(source); isType(id) {
			l.failure = w.makes(id, arguments)
		}
		if row := w.Row(source); row != nil && row.Effect == "skip" {
			l.by = bySkip
		}
	}
	if source.Valid() {
		l.failure.value = value
	}
	if l.failure.unknown {
		// Something unknown is thrown here. That the code which makes it may throw
		// something unknown as well adds nothing.
		kept := slices.DeleteFunc(slices.Clone(w.out[made:]), func(o leaving) bool { return o.exit.Implicit && o.failure.unknown })
		w.out = append(w.out[:made:made], kept...)
	}
	w.leave(l, n)
}
