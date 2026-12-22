package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// state is where the walk of one test is and what holds there. It reads no
// source.
type state struct {
	*Lowerer
	test *graph.Test

	now     flow
	out     []leaving
	region  *graph.Region
	ends    *target  // the function that is the test
	runners []string // the framework that runs the test, if it is known
	place

	controls    []*graph.Value
	conditional bool     // the region is not entered on every path
	handling    *failure // what the innermost handler caught

	watcher
	kinds
	memory
	bounds
	order int
}

// watcher knows whether anything looks at how the code being read is left.
type watcher struct {
	watched  int
	watching syntax.Node // the innermost region that looks
	version  int         // goes up with everything a handler could notice
	raisedAt int
}

// bounds counts what has a limit.
type bounds struct {
	nodes, frames int
	most          int         // the most paths at one point
	full          bool        // there were too many, and paths no longer split
	statement     syntax.Node // the one being read
	reached       map[string]bool
}

// walker reads the source of one test.
type walker struct{ state }

func (w *state) span(n syntax.Node) graph.Span {
	s := n.Span()
	return graph.Span{Path: n.Tree().Path(), Line: s.Line, Column: s.Column, Start: s.Start, End: s.End}
}

func (w *state) nextOrder() int {
	w.order++
	return w.order
}

func (w *state) newRegion(kind string, at syntax.Node, parent *graph.Region) *graph.Region {
	r := &graph.Region{Kind: kind, Parent: parent, Span: w.span(at), Order: w.nextOrder()}
	w.test.Regions = append(w.test.Regions, r)
	return r
}

// in runs code in a region of its own. sometimes says that not every path of
// the region around it enters.
func (w *state) in(kind string, at syntax.Node, sometimes bool, run func()) *graph.Region {
	outer, conditional := w.region, w.conditional
	r := w.newRegion(kind, at, outer)
	w.region, w.conditional = r, conditional || sometimes
	w.record(r)
	run()
	w.region, w.conditional = outer, conditional
	return r
}

func (w *state) keep(v *graph.Value) *graph.Value {
	w.test.Values = append(w.test.Values, v)
	return v
}

func (w *state) owner(b resolve.Binding) *frame { return w.activation(functionAround(b.Scope)) }

func (w *state) frameAround(declaration syntax.Node) *frame {
	return w.activation(functionAround(declaration.Parent()))
}

// activation finds the frame of a function among those the current code sees.
func (w *state) activation(function syntax.Node) *frame {
	for f := w.frame; f != nil && function.Valid(); f = f.up {
		if f.function == function {
			return f
		}
	}
	return w.globals
}
