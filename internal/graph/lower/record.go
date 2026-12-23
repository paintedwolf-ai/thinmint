package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func (w *state) newCheck(at syntax.Node, kind string, operands ...*graph.Value) *graph.Check {
	c := &graph.Check{Span: w.span(at), Kind: kind, Expr: textOf(stated(at)), Controls: slices.Clone(w.controls)}
	c.Operands = slices.DeleteFunc(operands, func(v *graph.Value) bool { return v == nil })
	c.CallSite = c.Span
	if w.frame.site != nil {
		c.CallSite = *w.frame.site
	}
	w.test.Checks = append(w.test.Checks, c)
	w.test.SetOrder(c, w.nextOrder())
	w.region.Checks = append(w.region.Checks, c)
	return c
}

// stated is what a check says by itself. Where the language has a statement for
// it, that is the condition, without the message or what the failure does.
func stated(at syntax.Node) syntax.Node {
	switch at.Kind() {
	case syntax.Arm:
		if test := at.One(syntax.PartTest); test.Valid() && len(at.All(syntax.PartPatterns)) == 0 {
			return test
		}
	case syntax.Call:
		if callee := at.One(syntax.PartCallee); callee.Kind() == syntax.Name && callee.Attr(syntax.AttrSpace) == "keyword" && len(at.All(syntax.PartArguments)) > 0 {
			return at.All(syntax.PartArguments)[0]
		}
	}
	return at
}

// compared reads a truth check of a comparison as the check it states.
func (w *state) compared(c *graph.Check, condition *graph.Value) {
	positive := true
	for condition != nil && condition.Kind == expressionKind && condition.Name == "!" && len(condition.Args) == 1 {
		condition, positive = condition.Args[0], !positive
	}
	if condition == nil {
		return
	}
	at := 0
	if !positive {
		at = 1
	}
	c.Kind, c.Operands = string([2]frameworks.Kind{frameworks.Truthy, frameworks.Falsy}[at]), []*graph.Value{condition}
	if condition.Kind != expressionKind || len(condition.Args) != 2 {
		return
	}
	left, right := condition.Args[0], condition.Args[1]
	if kinds, ok := comparisons[condition.Name]; ok {
		c.Operands = []*graph.Value{left, right}
		if !positive && kinds[0].Ordered() && !w.comparable(left, right) {
			c.Kind, c.Variant = string(kinds[0]), "negated" // NaN is on neither side
			return
		}
		c.Kind = string(kinds[at])
	} else if condition.Name == symbol(syntax.OpIn) {
		c.Kind, c.Operands = string([2]frameworks.Kind{frameworks.Contains, frameworks.Excludes}[at]), []*graph.Value{right, left}
	} else if condition.Name == symbol(syntax.OpNotIn) {
		c.Kind, c.Operands = string([2]frameworks.Kind{frameworks.Excludes, frameworks.Contains}[at]), []*graph.Value{right, left}
	}
}

// comparisons gives the check that a comparison in a truth check states, and
// the one that its negation states.
var comparisons = map[string][2]frameworks.Kind{
	"==": {frameworks.Equal, frameworks.NotEqual}, "!=": {frameworks.NotEqual, frameworks.Equal},
	"===": {frameworks.Identity, frameworks.Nonidentity}, "!==": {frameworks.Nonidentity, frameworks.Identity},
	"<": {frameworks.Lt, frameworks.Ge}, "<=": {frameworks.Le, frameworks.Gt},
	">": {frameworks.Gt, frameworks.Le}, ">=": {frameworks.Ge, frameworks.Lt},
}

func (w *state) sometimesIf(is bool, run func()) {
	if is {
		w.sometimes(run)
	} else {
		run()
	}
}
