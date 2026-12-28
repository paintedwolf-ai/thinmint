package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func (f *frame) invocation() *graph.Invocation {
	if f == nil || !f.site.Valid() {
		return nil
	}
	if f.route == nil {
		f.route = &graph.Invocation{Span: spanOf(f.site), Caller: f.caller.invocation()}
	}
	return f.route
}

func (w *state) newCheck(at syntax.Node, kind string, operands ...*graph.Value) *graph.Check {
	return w.statedCheck(at, stated(at), kind, operands...)
}

func (w *state) statedCheck(at, source syntax.Node, kind string, operands ...*graph.Value) *graph.Check {
	c := &graph.Check{Span: spanOf(at), Kind: kind, Controls: slices.Clone(w.controls)}
	if source.Valid() {
		c.Expr, c.ExpressionHash = textOf(source), lifecycle.SyntaxDigest(source)
	}
	c.Operands = slices.DeleteFunc(slices.Clone(operands), func(v *graph.Value) bool { return v == nil })
	c.CallSite = w.frame.invocation()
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
func (w *knowledge) compared(c *graph.Check, condition *graph.Value) {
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
	if w.constant(c, condition, positive) {
		return
	}
	if condition.Kind != expressionKind || len(condition.Args) != 2 {
		return
	}
	left, right := condition.Args[0], condition.Args[1]
	if sides := w.about[condition].sides; len(sides) == 2 && !composed(condition) {
		c.Original, c.Binding = w.spelled(sides, condition.Args)
	}
	if kinds, ok := comparisons[condition.Name]; ok {
		c.Comparison = condition
		c.Operands = []*graph.Value{left, right}
		if !positive && kinds[0].Ordered() && !w.comparable(left, right) {
			c.Kind, c.Variant = string(kinds[0]), "negated" // NaN is on neither side
			return
		}
		c.Kind = string(kinds[at])
		excludesNull(c)
	} else if condition.Name == symbol(syntax.OpIn) {
		c.Comparison = condition
		c.Kind, c.Operands = string([2]frameworks.Kind{frameworks.Contains, frameworks.Excludes}[at]), []*graph.Value{right, left}
		slices.Reverse(c.Original)
	} else if condition.Name == symbol(syntax.OpNotIn) {
		c.Comparison = condition
		c.Kind, c.Operands = string([2]frameworks.Kind{frameworks.Excludes, frameworks.Contains}[at]), []*graph.Value{right, left}
		slices.Reverse(c.Original)
	}
}

// excludesNull reads a check that a value differs from null as what it states:
// that there is a value.
func excludesNull(c *graph.Check) {
	if c.Kind != string(frameworks.NotEqual) && c.Kind != string(frameworks.Nonidentity) || len(c.Operands) != 2 {
		return
	}
	at := slices.IndexFunc(c.Operands, func(v *graph.Value) bool { return v.Kind == "null" })
	if at < 0 {
		return
	}
	// Presence checks against different null values constrain different inputs.
	if raw := c.Operands[at].Raw; raw != "" && raw != "null" {
		c.Variant = raw
	}
	c.Kind, c.Operands = string(frameworks.Present), []*graph.Value{c.Operands[1-at]}
	if len(c.Original) == 2 {
		c.Original = []string{c.Original[1-at]}
	}
}

// constant reads a truth check whose outcome the source itself writes down.
func (w *knowledge) constant(c *graph.Check, condition *graph.Value, positive bool) bool {
	known := w.about[condition]
	literal := known.written && known.literal.Form == "bool" && known.literal.Complete && encloses(c.Span, condition.Span)
	if !literal && !w.always(c.Span, condition) {
		return false
	}
	c.Kind, c.Variant = "constant", ""
	switch {
	case !positive:
		c.Variant = "negated"
	case !literal:
		c.Variant = "always_true"
	}
	return true
}

// always says that a condition written inside a place is true whatever the code
// under test does. A value that a name leads to is not written there.
func (w *knowledge) always(at graph.Span, v *graph.Value) bool {
	if v == nil || !encloses(at, v.Span) {
		return false
	}
	within := func(a *graph.Value) bool { return w.always(at, a) }
	switch {
	case w.about[v].written:
		is, known := truthOf(*w.about[v].literal, w.rules.ValueFalsy)
		return known && is
	case w.signedNumber(v):
		return within(v.Args[0])
	case v.Kind == collectionKind && convertsTruth(w.rules.ValueFalsy):
		if !w.truthDependsOnContents() {
			return true
		}
		least, _ := w.size(v)
		return least > 0
	case v.Kind == expressionKind && v.Name == symbol(syntax.OpOr):
		return slices.ContainsFunc(v.Args, within)
	case v.Kind == expressionKind && v.Name == symbol(syntax.OpAnd):
		return !slices.ContainsFunc(v.Args, func(a *graph.Value) bool { return !within(a) })
	}
	return false
}

func encloses(outer, inner graph.Span) bool {
	return outer.Path == inner.Path && outer.Start <= inner.Start && inner.End <= outer.End
}

func (w *knowledge) bindingMatch(nodes []syntax.Node) graph.BindingMatch {
	if len(nodes) != 2 || nodes[0].Kind() != syntax.Name || nodes[1].Kind() != syntax.Name {
		return graph.NotSameBinding
	}
	a, b := w.names.Identity(nodes[0]).Binding, w.names.Identity(nodes[1]).Binding
	if a == (resolve.Binding{}) || b == (resolve.Binding{}) {
		return graph.BindingUnknown
	}
	if a == b {
		return graph.SameBinding
	}
	return graph.NotSameBinding
}

// spelled gives the operands of a check as they are written. A literal that is
// written there has the text that its value has, whatever the quotes are.
func (w *knowledge) spelled(nodes []syntax.Node, values []*graph.Value) ([]string, graph.BindingMatch) {
	out := make([]string, 0, len(nodes))
	for i, n := range nodes {
		if w.about[values[i]].written && n.Kind() == syntax.Literal {
			out = append(out, values[i].Raw)
		} else {
			out = append(out, textOf(n))
		}
	}
	return out, w.bindingMatch(nodes)
}

// comparisons gives the check that a comparison in a truth check states, and
// the one that its negation states.
var comparisons = map[string][2]frameworks.Kind{
	"==": {frameworks.Equal, frameworks.NotEqual}, "!=": {frameworks.NotEqual, frameworks.Equal},
	string(syntax.OpIdentity): {frameworks.Identity, frameworks.Nonidentity}, string(syntax.OpNotIdentity): {frameworks.Nonidentity, frameworks.Identity},
	"===": {frameworks.Identity, frameworks.Nonidentity}, "!==": {frameworks.Nonidentity, frameworks.Identity},
	"<": {frameworks.Lt, frameworks.Ge}, "<=": {frameworks.Le, frameworks.Gt},
	">": {frameworks.Gt, frameworks.Le}, ">=": {frameworks.Ge, frameworks.Lt},
}

func (w *ways) sometimesIf(is bool, run func()) {
	if is {
		w.sometimes(run)
	} else {
		run()
	}
}
