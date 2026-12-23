package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// verdictOf is a value that tells how a comparison ended. A branch on it that
// fails the test is a check with the meaning of the comparison.
type verdictOf struct {
	step       checks.Step
	subject    *graph.Value
	operands   []*graph.Value
	difference bool         // the value is empty exactly if the comparison held
	check      *graph.Check // the comparison was a check already
}

// verdict finds the comparison that decides a condition. held is what the
// condition is when the comparison held.
func (w *knowledge) verdict(condition *graph.Value) (of *verdictOf, held bool) {
	if condition == nil {
		return nil, false
	}
	if of := w.about[condition].verdict; of != nil {
		if of.difference && !slices.Contains(w.rules.ValueFalsy, "empty_text") {
			return nil, false
		}
		return of, !of.difference
	}
	if condition.Kind != expressionKind {
		return nil, false
	}
	if condition.Name == "!" && len(condition.Args) == 1 {
		of, held = w.verdict(condition.Args[0])
		return of, !held
	}
	if len(condition.Args) != 2 {
		return nil, false
	}
	value, other := condition.Args[0], w.about[condition.Args[1]].literal
	if other == nil {
		value, other = condition.Args[1], w.about[condition.Args[0]].literal
	}
	equal := condition.Name == "==" || condition.Name == "==="
	sized := value.SizeKind == graph.SizeStandard && len(value.Args) == 1 && other != nil && other.Form == "number"
	some := sized && (condition.Name == ">" && value == condition.Args[0] || condition.Name == "<" && value == condition.Args[1])
	if other == nil || !equal && !some && condition.Name != "!=" && condition.Name != "!==" {
		return nil, false
	}
	of = w.about[value].verdict
	if sized {
		of = w.about[value.Args[0]].verdict
	}
	switch {
	case of == nil:
		return nil, false
	case of.difference:
		is, known := truthOf(*other, []string{"zero", "empty_text"})
		if !known || is || other.Form == "bool" {
			return nil, false
		}
		return of, equal
	case other.Form == "bool":
		return of, equal == (other.Value == "true")
	}
	return nil, false
}

// compares gives the value of a comparison that fails nothing by itself.
func (r *reading) compares(s checks.Step, subject *graph.Value, operands []*graph.Value) *graph.Value {
	v := subject // the record of a double is what it is compared with
	if s.Kind != frameworks.Interaction {
		v = r.effect(s, subject, operands)
	}
	r.about[v] = about{verdict: &verdictOf{step: s, subject: subject, operands: operands, difference: s.Row.Returns == "difference"}}
	return v
}

// passed is the value of a check that says whether it held. A call that made no
// check of this test has the value that it gave.
func (r *reading) passed(n syntax.Node, s checks.Step, gave *graph.Value) *graph.Value {
	if gave != nil && r.about[gave].verdict != nil {
		return gave
	}
	all := r.test.Checks
	recorded := len(all) > 0 && all[len(all)-1].Span == r.span(s.At)
	if !recorded && gave != nil {
		return gave
	}
	v := r.made(n, "call")
	if recorded {
		r.about[v] = about{verdict: &verdictOf{check: all[len(all)-1]}}
	}
	return v
}

// states writes the meaning of a step into a check, or its opposite.
func (w *knowledge) states(c *graph.Check, s checks.Step, subject *graph.Value, operands []*graph.Value, opposite bool) {
	kind, negated := s.Kind, s.Negated
	if opposite {
		other, ok := kind.Negate()
		if ok && !negated && (!kind.Ordered() || len(operands) > 0 && w.comparable(subject, operands[0])) {
			kind = other
		} else {
			negated = !negated
		}
	}
	c.Kind, c.Variant, c.Original = string(kind), "", nil
	if negated {
		c.Variant = "negated"
	}
	if len(s.Unknown) > 0 || len(s.Gaps) > 0 {
		c.Kind = "condition"
	}
	c.Operands = slices.DeleteFunc(append([]*graph.Value{subject}, operands...), func(v *graph.Value) bool { return v == nil })
	plain := !slices.ContainsFunc(s.Compares, func(by frameworks.Comparison) bool {
		return !w.plainly(by, subject) || slices.ContainsFunc(operands, func(v *graph.Value) bool { return !w.plainly(by, v) })
	})
	if !plain && !tolerant(c, s, subject, operands) {
		c.Kind = "condition"
	}
	c.Original = w.writtenAs(s, subject, operands)
	excludesNull(c)
}

// writtenAs gives the operands of a step as they are written, or nothing where
// they do not match the values one by one.
func (w *knowledge) writtenAs(s checks.Step, subject *graph.Value, operands []*graph.Value) []string {
	var nodes []syntax.Node
	var values []*graph.Value
	if subject != nil && s.Subject.Node.Valid() {
		nodes, values = append(nodes, s.Subject.Node), append(values, subject)
	}
	for _, o := range s.Operands {
		switch {
		case o.Role == frameworks.AsMessage || o.Role == frameworks.AsHandle:
		case o.Node.Valid():
			nodes = append(nodes, o.Node)
		default:
			return nil
		}
	}
	if values = append(values, operands...); len(nodes) != len(values) {
		return nil
	}
	return w.spelled(nodes, values)
}

// comparable says that one of two values is less than the other or equal to it.
func (w *knowledge) comparable(a, b *graph.Value) bool {
	return w.ordered(a) && w.ordered(b) && a.Type == b.Type
}

// ordered says that a value is on one side of every other such value, as NaN is
// not.
func (w *knowledge) ordered(v *graph.Value) bool {
	if v == nil {
		return false
	}
	known := w.about[v]
	return known.ordered || v.SizeOf != nil || known.literal != nil && known.literal.Complete && (known.literal.Form == "number" || known.literal.Form == "text")
}

// handled says whether a call that names the test's handle acts on this test, and
// gives what it names instead. A value that is certainly something else does not.
// What stops the test does so through any handle, since it ends the goroutine.
func (r *reading) handled(s checks.Step) (verdict, *graph.Value) {
	if !failing(s.Row) {
		if v := r.madeReceiver(s.At); v != nil {
			return perhaps, v // the condition for it is not in what the handle knows
		}
	}
	for _, o := range s.Operands {
		if o.Role != frameworks.AsHandle {
			continue
		}
		v := r.valueOf(o.Node)
		switch {
		case v != nil && v.TestingHandle:
		case v != nil && r.about[v].literal != nil, v != nil && r.about[v].apart && !failing(s.Row) && s.Row.Effect != "step":
			return no, v
		default:
			return perhaps, v
		}
	}
	return yes, nil
}

// madeReceiver is the handle that a method is called on, if the code may have
// made it.
func (r *reading) madeReceiver(at syntax.Node) *graph.Value {
	callee := at.One(syntax.PartCallee)
	if !callee.Valid() || callee.Kind() != syntax.Member || !callee.One(syntax.PartObject).Valid() {
		return nil
	}
	w := places{r.walker}
	s := w.placeAt(callee.One(syntax.PartObject))
	if s == nil {
		return nil
	}
	if v := w.inPlace(s); r.mayBeMade(v, map[*graph.Value]bool{nil: true}) {
		return v
	}
	return nil
}

// mayBeMade says that a value is a handle that the code made, was one before
// other code may have changed it, or is one on some path.
func (r *reading) mayBeMade(v *graph.Value, seen map[*graph.Value]bool) bool {
	if seen[v] {
		return false
	}
	seen[v] = true
	known := r.about[v]
	return known.apart || r.mayBeMade(known.was, seen) || v.Kind == joinKind && slices.ContainsFunc(v.Deps, func(x *graph.Value) bool { return r.mayBeMade(x, seen) })
}

// besides records a check that cannot fail this test. The test can still ask how
// it ended: by the value that it gives, or by its handle.
func (r *reading) besides(s checks.Step, handle, subject *graph.Value, operands []*graph.Value) *graph.Value {
	var v *graph.Value
	if asked := !s.At.Parent().Valid() || s.At.Parent().Kind() != syntax.Block; asked && s.Row.Returns == "passed" && !s.Row.Each && s.Kind != frameworks.Interaction {
		v = r.compares(s, subject, operands)
	} else {
		v = r.effect(s, subject, operands)
	}
	if r.about[handle].apart {
		v.Origin.Total = true
		found := r.memberSlot(handle, "failed")
		if before := r.now.env.get(found); before != nil {
			v.Deps = append(v.Deps, before)
		}
		r.put(r.now.env, found, v)
	}
	return v
}
