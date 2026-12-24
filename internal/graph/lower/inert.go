package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// dropped records a comparison in the test that is a statement by itself, so
// nothing asks how it ended.
func (w *walker) dropped(n syntax.Node, v *graph.Value) {
	if v == nil {
		return
	}
	if first, only := (chooser{w}).onlyChooses(n); only != no {
		if v.Span == w.span(n) { // the second operand has a value too
			v = v.Args[0]
		}
		variant := "discarded"
		if only == perhaps {
			variant = graph.PerhapsInert
		}
		w.inert(first, variant, v)
		return
	}
	if v.Span != w.span(n) { // the value of a part of it, where the rest decides something
		return
	}
	if n.Kind() == syntax.OperatorNode || n.Kind() == syntax.Call {
		w.inert(n, "discarded", v)
	}
}

// chooser looks for a condition that only decides whether something is written.
type chooser struct{ *walker }

// onlyChooses gives the first operand of an "and" or "or" whose other operand
// cannot fail the test, so that the first decides nothing else.
func (w chooser) onlyChooses(n syntax.Node) (first syntax.Node, only verdict) {
	if n.Kind() != syntax.OperatorNode || len(n.Ops()) != 1 || n.Ops()[0] != syntax.OpAnd && n.Ops()[0] != syntax.OpOr {
		return first, no
	}
	operands := n.All(syntax.PartOperands)
	if len(operands) != 2 || operands[1].Kind() != syntax.Call {
		return operands[0], no
	}
	return operands[0], w.harmlessCall(operands[1])
}

// harmlessCall says that a call only writes something, or runs a function that
// has no modeled effect that can decide the test.
func (w chooser) harmlessCall(n syntax.Node) verdict {
	if _, ok := w.asRow(n); ok {
		if w.writes(n) {
			return yes
		}
		return no
	}
	fns, complete, _ := w.Functions(n.One(syntax.PartCallee))
	if !complete || len(fns) == 0 {
		return perhaps
	}
	out := w.harmless(fns[0])
	for _, fn := range fns[1:] {
		if w.harmless(fn) != out {
			return perhaps
		}
	}
	return out
}

func (w chooser) harmless(fn syntax.Node) verdict {
	s := w.summary(fn)
	switch {
	case s.acts == yes || s.throws || s.generates || fn.Has(syntax.IsAsync):
		return no
	case len(s.writes) != 0 || len(s.changes) != 0 || s.output == redirectedOutput:
		return no
	case s.output == standardOutput && len(w.streams) != 0:
		return no
	case s.acts == perhaps || s.open || s.hides:
		return perhaps
	}
	return yes
}

// A helper may write to several streams. Any redirection dominates
// standard output, which matters only when a stream is captured.
type outputKind uint8

const (
	noStream outputKind = iota
	standardOutput
	redirectedOutput
)

func outputOf(s checks.Step) outputKind {
	if s.Row.Stream == "redirected" || slices.Contains(s.Unknown, "stream") {
		return redirectedOutput
	}
	if s.Row.Stream != "" {
		return standardOutput
	}
	return noStream
}

// A redirected or captured write can affect a later assertion.
func (w chooser) writes(n syntax.Node) bool {
	e, ok := w.Read(w.runners, w.holds, n)
	if !ok || len(e.Gaps) != 0 || len(e.Steps) != 1 || e.Steps[0].Row == nil || e.Steps[0].Row.Effect != "output" {
		return false
	}
	step := e.Steps[0]
	return outputOf(step) != redirectedOutput && !slices.Contains(w.streams, step.Row.Stream)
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
	c.Variant = variant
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

// onlyOutput says that an arm does nothing but write something.
func (w chooser) onlyOutput(arm syntax.Node) bool {
	items := []syntax.Node{arm.One(syntax.PartBody)}
	if items[0].Valid() && items[0].Kind() == syntax.Block {
		items = items[0].All(syntax.PartItems)
	}
	return len(items) > 0 && !slices.ContainsFunc(items, func(i syntax.Node) bool {
		return !i.Valid() || i.Kind() != syntax.Call || !w.writes(i)
	})
}
