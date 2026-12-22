package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// check records a check, and the way the code goes on when it fails.
func (w *walker) check(s checks.Step, subject *graph.Value, operands []*graph.Value) *graph.Value {
	c := w.newCheck(s.At, string(s.Kind), append([]*graph.Value{subject}, operands...)...)
	c.Fatal = failing(s.Row)
	if s.Negated {
		c.Variant = "negated"
	}
	for _, o := range s.Operands {
		c.Original = append(c.Original, w.text(o.Node))
	}
	if len(s.Unknown) > 0 || len(s.Gaps) > 0 {
		c.Kind = "condition"
	}
	condition := subject
	if s.Kind == frameworks.Falsy && subject != nil {
		condition = w.expression(s.At, "!", subject)
	}
	if s.Kind != frameworks.Truthy && s.Kind != frameworks.Falsy {
		condition = w.asExpression(s, subject, operands)
	} else {
		w.compared(c, condition)
	}
	w.decide(s, c, condition)
	return c.Caught
}

func (w *walker) newCheck(at syntax.Node, kind string, operands ...*graph.Value) *graph.Check {
	c := &graph.Check{Span: w.span(at), Kind: kind, Expr: w.text(at), Controls: slices.Clone(w.controls)}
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

// comparisons gives the check that a comparison in a truth check states, and
// the one that its negation states.
var comparisons = map[string][2]frameworks.Kind{
	"==": {frameworks.Equal, frameworks.NotEqual}, "!=": {frameworks.NotEqual, frameworks.Equal},
	"===": {frameworks.Identity, frameworks.Nonidentity}, "!==": {frameworks.Nonidentity, frameworks.Identity},
	"<": {frameworks.Lt, frameworks.Ge}, "<=": {frameworks.Le, frameworks.Gt},
	">": {frameworks.Gt, frameworks.Le}, ">=": {frameworks.Ge, frameworks.Lt},
}

// compared reads a truth check of a comparison as the check it states.
func (w *walker) compared(c *graph.Check, condition *graph.Value) {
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
		c.Kind, c.Operands = string(kinds[at]), []*graph.Value{left, right}
	} else if condition.Name == symbol(syntax.OpIn) {
		c.Kind, c.Operands = string([2]frameworks.Kind{frameworks.Contains, frameworks.Excludes}[at]), []*graph.Value{right, left}
	} else if condition.Name == symbol(syntax.OpNotIn) {
		c.Kind, c.Operands = string([2]frameworks.Kind{frameworks.Excludes, frameworks.Contains}[at]), []*graph.Value{right, left}
	}
}

// asExpression is the condition under which a check with two operands holds.
func (w *walker) asExpression(s checks.Step, subject *graph.Value, operands []*graph.Value) *graph.Value {
	if subject == nil || len(operands) != 1 || s.Negated || len(s.Compares) > 0 || s.Subject.View != "" {
		return nil
	}
	for name, kinds := range comparisons {
		if kinds[0] == s.Kind {
			v := &graph.Value{Kind: expressionKind, Name: name, Args: []*graph.Value{subject, operands[0]}}
			return v
		}
	}
	return nil
}

// decide records the check on the paths where it can hold. On a path where it
// cannot, or where something looks at its failure, the code leaves.
func (w *walker) decide(s checks.Step, c *graph.Check, condition *graph.Value) {
	w.record(c)
	if condition != nil {
		holds, fails := w.now, flow{env: w.now.env.push()}
		holds.paths = nil
		for _, p := range w.now.paths {
			if is, known := w.truth(&p, condition); known && !is {
				fails.paths = append(fails.paths, p)
			} else {
				holds.paths = append(holds.paths, p)
			}
		}
		if fails.live() {
			base := w.now.env
			w.now = fails
			w.sometimesIf(holds.live(), func() { w.fail(s.At, s.Row.Failure, failure{assertion: true}, c) })
			holds.env = holds.env.push()
			w.now = w.join(base, holds, w.now)
		}
	}
	if !failing(s.Row) || !w.now.live() {
		return
	}
	l := leaving{by: byThrow, failure: failure{assertion: true}}
	switch s.Row.Failure {
	case "end_function":
		l.by, l.to, l.settled = byFailure, w.frame.target, true
	case "end_test", "end_process":
		l.by, l.settled = byFailure, true
	}
	w.mayLeave(l, s.At, c)
}

func (w *walker) sometimesIf(is bool, run func()) {
	if is {
		w.sometimes(run)
	} else {
		run()
	}
}

// assertion reads an arm that only fails the test as a check of the condition
// that avoids it. from is where the exits of the arm start.
func (w *walker) assertion(arm syntax.Node, guard *graph.Value, from int, recorded bool) *graph.Check {
	if !recorded && (w.now.live() || from == len(w.out)) {
		return nil
	}
	fatal := !recorded
	for _, l := range w.out[from:] {
		if l.exit.Implicit {
			continue
		}
		if l.by != byFailure && (l.by != byThrow || w.watched > 0) {
			return nil
		}
	}
	c := w.newCheck(arm, string(frameworks.Falsy), guard)
	c.Controls = slices.DeleteFunc(c.Controls, func(v *graph.Value) bool { return v == guard })
	c.Fatal = fatal
	w.compared(c, w.expression(arm, "!", guard))
	if w.watched == 0 {
		// The failure of a check is not a path of its own, unless something
		// looks at it.
		w.out = w.out[:from]
		w.now = flow{env: w.now.env.push()}
	}
	return c
}
