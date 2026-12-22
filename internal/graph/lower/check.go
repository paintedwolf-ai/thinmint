package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// check records a check, and the way the code goes on when it fails.
func (r *reading) check(s checks.Step, subject *graph.Value, operands []*graph.Value) *graph.Value {
	c := r.newCheck(s.At, string(s.Kind), append([]*graph.Value{subject}, operands...)...)
	c.Fatal = failing(s.Row)
	if s.Negated {
		c.Variant = "negated"
	}
	for _, o := range s.Operands {
		c.Original = append(c.Original, r.text(o.Node))
	}
	if len(s.Unknown) > 0 || len(s.Gaps) > 0 {
		c.Kind = "condition"
	}
	condition := subject
	if s.Kind == frameworks.Falsy && subject != nil {
		condition = r.expression(s.At, "!", subject)
	}
	if s.Kind != frameworks.Truthy && s.Kind != frameworks.Falsy {
		condition = r.asExpression(s, subject, operands)
	} else {
		r.compared(c, condition)
	}
	r.decide(s, c, condition)
	return c.Caught
}

// asExpression is the condition under which a check with two operands holds.
func (r *reading) asExpression(s checks.Step, subject *graph.Value, operands []*graph.Value) *graph.Value {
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
func (r *reading) decide(s checks.Step, c *graph.Check, condition *graph.Value) {
	r.record(c)
	if condition != nil {
		holds, fails := r.now, flow{env: r.now.env.push()}
		holds.paths = nil
		for _, p := range r.now.paths {
			if is, known := r.truth(&p, condition); known && !is {
				fails.paths = append(fails.paths, p)
			} else {
				holds.paths = append(holds.paths, p)
			}
		}
		if fails.live() {
			base := r.now.env
			r.now = fails
			r.sometimesIf(holds.live(), func() { r.fail(s.At, s.Row.Failure, failure{assertion: true}, c) })
			holds.env = holds.env.push()
			r.now = r.join(base, holds, r.now)
		}
	}
	if !failing(s.Row) || !r.now.live() {
		return
	}
	l := leaving{by: byThrow, failure: failure{assertion: true}}
	switch s.Row.Failure {
	case "end_function":
		l.by, l.to, l.settled = byFailure, r.frame.target, true
	case "end_test", "end_process":
		l.by, l.settled = byFailure, true
	}
	r.mayLeave(l, s.At, c)
}

// assertion reads an arm that only fails the test as a check of the condition
// that avoids it. from is where the exits of the arm start.
func (w *state) assertion(arm syntax.Node, guard *graph.Value, from int, recorded bool) *graph.Check {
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
