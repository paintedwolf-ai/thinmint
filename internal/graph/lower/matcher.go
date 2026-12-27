package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// matcher makes a value that the equality of the language asks, such as a
// tolerance. Making it checks nothing.
func (r *reading) matcher(n syntax.Node, e checks.Expression) *graph.Value {
	s := checks.Step{At: n, Row: &frameworks.CheckRow{Effect: "check"}}
	if len(e.Steps) > 0 {
		s = e.Steps[len(e.Steps)-1]
	}
	if s.Row.Effect != "check" {
		return r.step(s)
	}
	if len(e.Steps) != 1 {
		s.Gaps = append(slices.Clone(s.Gaps), checks.Gap{At: n, Reason: "a matcher of several parts"})
	}
	operands := r.operands(n, s.Operands)
	for _, g := range append(slices.Clone(e.Gaps), s.Gaps...) {
		if g.At != n {
			r.valueOf(g.At)
		}
	}
	s.Gaps = append(slices.Clone(s.Gaps), e.Gaps...)
	v := r.effect(s, nil, operands)
	v.Origin.Total = true
	r.about[v] = about{matcher: &verdictOf{step: s, operands: operands}}
	return v
}

// asks gives the matcher that an operand of an equality is, if it is one.
func (w operators) asks(n syntax.Node, v *graph.Value) *graph.Value {
	if w.about[v].matcher != nil || n.Kind() != syntax.Name && n.Kind() != syntax.Member {
		return v
	}
	if e, ok := w.asMatcher(n); ok {
		return w.reading().matcher(n, e)
	}
	return v
}

// equality compares two values. A matcher on either side is asked about the
// other one.
func (w operators) equality(n syntax.Node, op syntax.Operator, left, right *graph.Value) *graph.Value {
	a, b := w.about[left].matcher, w.about[right].matcher
	inside := w.hasMatcher(left, map[*graph.Value]bool{}) || w.hasMatcher(right, map[*graph.Value]bool{})
	if a == nil && b == nil && !inside {
		return w.expression(n, symbol(op), left, right)
	}
	of := &verdictOf{subject: left, operands: []*graph.Value{right}}
	switch {
	case inside || a != nil && b != nil:
		of.step = checks.Step{At: n, Gaps: []checks.Gap{{At: n, Reason: "a matcher inside a value"}}}
	case a != nil:
		of.step, of.subject, of.operands = a.step, right, a.operands
	default:
		of.step, of.operands = b.step, b.operands
	}
	v := w.expression(n, symbol(syntax.OpEq), left, right)
	w.about[v] = about{verdict: of}
	if op == syntax.OpNe {
		return w.expression(n, "!", v)
	}
	return v
}

// hasMatcher says that a value holds a matcher somewhere inside.
func (w *knowledge) hasMatcher(v *graph.Value, seen map[*graph.Value]bool) bool {
	if v == nil || seen[v] {
		return false
	}
	seen[v] = true
	return holds(v) && slices.ContainsFunc(v.Args, func(a *graph.Value) bool {
		return a != nil && (w.about[a].matcher != nil || a.Wildcard || w.hasMatcher(a, seen))
	})
}

// scalarList requires at least one defined entry and no opaque elements.
func scalarList(v *graph.Value) bool {
	list := listValue(v)
	if list == nil || len(list.Args) == 0 {
		return false
	}
	for _, x := range list.Args {
		if x.Unknown || x.Mutated || x.Killed || !(x.Kind == "text" || x.Kind == "bool" || x.Kind == "number" && x.NumberKind == graph.DefaultNumber) {
			return false
		}
	}
	return true
}

// plainly says that a way to compare gives what plain equality does for a value
// written in the source. No rule replays a check against any other value.
func (w *knowledge) plainly(by frameworks.Comparison, v *graph.Value) bool {
	switch by {
	case "same_value":
		return true // the check retains identity except for proven literal equality
	case "deep", "same_type", "identical", "own", "method":
	default:
		return false
	}
	if v == nil {
		return true
	}
	if l := w.about[v].literal; l != nil {
		return l.Form != "null" && l.Number != "real" || by != "own" && by != "method"
	}
	return !holds(v) || by == "deep" || by == "same_type"
}

// An allclose check compares actual with expected using an absolute
// tolerance, optionally widened to the larger of it and a relative tolerance.
func tolerant(c *graph.Check, s checks.Step, subject *graph.Value, operands []*graph.Value) bool {
	if !slices.Equal(s.Compares, []frameworks.Comparison{"close"}) || c.Kind != string(frameworks.Equal) || c.Variant != "" || subject == nil {
		return false
	}
	if len(c.Operands) != 1+len(operands) {
		return false
	}
	var expected, absolute, relative, i int
	for _, o := range s.Operands {
		if o.Role == frameworks.AsMessage || o.Role == frameworks.AsHandle {
			continue
		}
		i++
		if o.Matcher != nil {
			return false
		}
		switch {
		case o.Role == frameworks.AsExpected && expected == 0:
			expected = i
		case o.Role != frameworks.AsTolerance:
			return false
		case o.Row.Unit == "absolute" && absolute == 0:
			absolute = i
		case o.Row.Unit == "relative" && relative == 0:
			relative = i
		default:
			return false
		}
	}
	if i != len(operands) || expected == 0 || absolute == 0 {
		return false
	}
	// An absent optional argument must not turn a combined row into an
	// absolute check. The row supplies defaults where they are known.
	combination := ""
	if relative != 0 {
		combination = "max"
	}
	if s.Row.Combines != combination {
		return false
	}
	c.Kind = "allclose"
	order := []int{0, expected, absolute, relative}
	values, spelling := slices.Clone(c.Operands), slices.Clone(c.Original)
	for j, at := range order[:i+1] {
		c.Operands[j] = values[at]
		if len(spelling) == len(values) {
			c.Original[j] = spelling[at]
		}
	}
	return true
}
