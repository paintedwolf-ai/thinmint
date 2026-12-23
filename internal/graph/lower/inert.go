package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// dropped records a comparison in the test that is a statement by itself, so
// nothing asks how it ended.
func (w *walker) dropped(n syntax.Node, v *graph.Value) {
	if v == nil || v.Span != w.span(n) { // the value of a part of it, where the rest decides something
		return
	}
	if n.Kind() == syntax.OperatorNode || n.Kind() == syntax.Call {
		w.inert(n, "discarded", v)
	}
}

// inert records a comparison that cannot fail the test. Where something looks
// at a failure, the comparison may be there to raise it.
func (w *walker) inert(n syntax.Node, variant string, v *graph.Value) {
	if v == nil || !w.now.live() || w.expecting() {
		return
	}
	if is, known := w.TestCode(functionAround(n)); !known || !is {
		return
	}
	operands := v.Args
	if of := w.about[v].verdict; of != nil {
		if of.check != nil {
			return
		}
		operands = append([]*graph.Value{of.subject}, of.operands...)
	} else if v.Name == "!" || !decides(v) {
		return
	}
	if !slices.ContainsFunc(operands, func(o *graph.Value) bool { return o != nil && w.about[o].literal == nil }) {
		return
	}
	c := w.newCheck(n, "inert", slices.Clone(operands)...)
	c.Variant = variant
	w.record(c)
}

// expecting says that a handler, a check or a resource may look at a failure of
// the code that runs. The cleanup of a function does not.
func (w *walker) expecting() bool {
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

// givesValue says that the last item of a block can be the value of its function, or
// of the choice that the block is an arm of.
func (w *walker) givesValue(block syntax.Node) bool {
	if arm := block.Parent(); arm.Valid() && arm.Kind() == syntax.Arm {
		if in := arm.Parent().Parent(); in.Valid() && in.Kind() != syntax.Block {
			return true
		}
	}
	fn := functionAround(block)
	return !fn.Valid() || w.ending(fn, &graph.Value{}) != nil
}

// onlyOutput says that an arm does nothing but write something.
func (w *walker) onlyOutput(arm syntax.Node) bool {
	items := []syntax.Node{arm.One(syntax.PartBody)}
	if items[0].Valid() && items[0].Kind() == syntax.Block {
		items = items[0].All(syntax.PartItems)
	}
	return len(items) > 0 && !slices.ContainsFunc(items, func(i syntax.Node) bool {
		if !i.Valid() || i.Kind() != syntax.Call {
			return true
		}
		e, ok := w.Read(w.runners, w.holds, i)
		return !ok || len(e.Gaps) > 0 || len(e.Steps) != 1 || e.Steps[0].Row == nil || e.Steps[0].Row.Effect != "output"
	})
}
