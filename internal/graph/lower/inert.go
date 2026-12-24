package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// dropped records a comparison in the test that is a statement by itself, so
// nothing asks how it ended.
func (w *walker) dropped(n syntax.Node, v *graph.Value) {
	if n.Kind() != syntax.OperatorNode && n.Kind() != syntax.Call {
		return
	}
	if v == nil || v.Span != w.span(n) || !w.now.live() || w.expecting() {
		return
	}
	if is, known := w.TestCode(functionAround(n)); !known || !is {
		return
	}
	operands := v.Args
	if of := w.about[v].verdict; of != nil {
		if len(of.checks) > 0 {
			return
		}
		operands = append([]*graph.Value{of.subject}, of.operands...)
	} else if v.Name == "!" || !decides(v) {
		return
	}
	if !slices.ContainsFunc(operands, func(o *graph.Value) bool { return o != nil && (w.about[o].literal == nil || o.OfProduction) }) {
		return
	}
	c := w.newCheck(n, "inert", slices.Clone(operands)...)
	w.record(c)
}

// expecting says that a handler, a check or a resource may look at a failure of
// the code that runs. The cleanup of a function does not.
func (w *ways) expecting() bool {
	for r := w.region; r != nil; r = r.Parent {
		if r.Kind == "expected_failure" {
			return true
		}
	}
	at := w.watching
	if w.watched == 0 || !at.Valid() || at.Kind() == syntax.Function || at.Kind() == syntax.Lambda {
		return false
	}
	return at.Kind() != syntax.Try || len(at.All(syntax.PartHandlers)) > 0
}

// valued says that the last item of a block can be the value of its function, or
// of the choice that the block is an arm of.
func (w *knowledge) valued(block syntax.Node) bool {
	if arm := block.Parent(); arm.Valid() && arm.Kind() == syntax.Arm {
		if in := arm.Parent().Parent(); in.Valid() && in.Kind() != syntax.Block {
			return true
		}
	}
	fn := functionAround(block)
	return !fn.Valid() || w.ending(fn, &graph.Value{}) != nil
}
