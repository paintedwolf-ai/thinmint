package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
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
	value := w.eval(n.One(syntax.PartValue))
	w.eval(n.One(syntax.PartCause))
	by := n.Attr(syntax.AttrForm)
	switch by {
	case byReturn:
		w.leave(leaving{by: by, to: w.returnsFrom(n.Attr(syntax.AttrLeaves)), value: value}, n)
	case byThrow:
		w.throw(n, value)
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

// throw raises a value, or without one what the handler around it caught.
func (w *walker) throw(n syntax.Node, value *graph.Value) {
	l := leaving{by: byThrow, value: value, failure: failure{unknown: true}}
	source := n.One(syntax.PartValue)
	switch {
	case !source.Valid():
		if w.handling != nil {
			l.failure = *w.handling
		}
	case value != nil && w.about[value].failure != nil:
		l.failure = *w.about[value].failure
	default:
		if source.Kind() == syntax.Call {
			source = source.One(syntax.PartCallee)
		}
		if id := typed(w.Identity(source)); id.Outcome != resolve.Unknown {
			l.failure = failure{types: []resolve.Identity{id}}
		}
		if row := w.Row(source); row != nil && row.Effect == "skip" {
			l.by = bySkip
		}
	}
	w.leave(l, n)
}
