package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// verdictCheck pairs a check emitted from a compound condition with the condition
// it tests and any failure exit already recorded for it.
type verdictCheck struct {
	check     *graph.Check
	condition *graph.Value
	failed    *graph.Exit
}

// verdictOf is a value that tells how a comparison ended. A branch on it that
// fails the test is a check with the meaning of the comparison.
type verdictOf struct {
	step       checks.Step
	subject    *graph.Value
	operands   []*graph.Value
	op         *graph.Operation // the comparison operation whose verdict this is
	difference bool             // the value is empty exactly if the comparison held
	checks     []verdictCheck   // the comparison was a check already, or several
	at         graph.Span       // span of the check call itself
	fallback   *graph.Exit      // shared unattributed failure exit when conjunct truth is lost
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
	equal := condition.Name == "==" || condition.Name == "===" || condition.Name == string(syntax.OpIdentity)
	sized := value.SizeInput() != nil && len(value.Args) == 1 && other != nil && other.Form == "number"
	some := sized && (condition.Name == ">" && value == condition.Args[0] || condition.Name == "<" && value == condition.Args[1])
	if other == nil || !equal && !some && condition.Name != "!=" && condition.Name != "!==" && condition.Name != string(syntax.OpNotIdentity) {
		return nil, false
	}
	of = w.about[value].verdict
	if sized {
		of = w.about[value.SizeInput()].verdict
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
	var op *graph.Operation
	if s.Kind != frameworks.Interaction {
		v = r.effect(s, subject, operands)
		op = v.Origin
	}
	known := about{verdict: &verdictOf{step: s, subject: subject, operands: operands, op: op, difference: s.Row.Returns == "difference"}}
	if s.Row.Kind == frameworks.Variant && s.Kind == frameworks.Equal {
		known.stands = r.asExpression(s, subject, operands)
	}
	r.about[v] = known
	return v
}

// passed is the value of a check that says whether it held.
func (r *reading) passed(n syntax.Node, s checks.Step) *graph.Value {
	v := r.made(n, "call")
	made := r.parts[s.At]
	if len(made) == 0 && r.lastCheck.check != nil && r.lastCheck.check.Span == spanOf(s.At) {
		made = []verdictCheck{r.lastCheck}
	} else if all := r.test.Checks; len(made) == 0 && len(all) > 0 && all[len(all)-1].Span == spanOf(s.At) {
		made = []verdictCheck{{check: all[len(all)-1]}}
	}
	if len(made) > 0 {
		r.about[v] = about{verdict: &verdictOf{checks: made, at: spanOf(s.At)}}
	}
	return v
}

func (w *knowledge) listBound(subject *graph.Value, operands []*graph.Value) bool {
	of := graph.SizeOf(subject)
	return listValue(of) != nil && len(operands) == 1 && operands[0].Kind == "number" && operands[0].NumberKind == graph.DefaultNumber && w.comparable(subject, operands[0])
}

// recordRelation is the single writer of Check.Relation. It captures the full
// relation stated by s before any lowering branch replaces Kind with "condition".
func recordRelation(c *graph.Check, s checks.Step, opposite bool) {
	kind, negated := s.Kind, s.Negated
	if opposite {
		if other, ok := kind.Negate(); ok && !negated {
			kind = other
		} else {
			negated = !negated
		}
	}
	var compares []string
	if len(s.Compares) > 0 {
		compares = make([]string, len(s.Compares))
		for i, by := range s.Compares {
			compares[i] = string(by)
		}
		slices.Sort(compares)
	}
	c.Relation = graph.CheckRelation{
		Present:  true,
		Kind:     string(kind),
		Negated:  negated,
		View:     s.Subject.View,
		Compares: compares,
		Open:     len(s.Gaps) > 0 || len(s.Unknown) > 0,
	}
}

// states writes the meaning of a step into a check, or its opposite.
func (w *knowledge) states(c *graph.Check, s checks.Step, subject *graph.Value, operands []*graph.Value, opposite bool) {
	recordRelation(c, s, opposite)
	kind, negated := s.Kind, s.Negated
	if opposite {
		other, ok := kind.Negate()
		if ok && !negated && (!kind.Ordered() || len(operands) > 0 && w.comparable(subject, operands[0])) {
			kind = other
		} else {
			negated = !negated
		}
	}
	c.Kind, c.Variant = string(kind), ""
	c.SameType = requiresSameType(s)
	if kind == frameworks.Type && s.Row != nil && s.Row.Kind == frameworks.Type {
		c.Accepts = w.instanceDomain(s, subject, operands)
	}
	if negated {
		c.Variant = "negated"
	} else if kind == frameworks.Present && s.Row != nil && s.Row.Kind == frameworks.Variant {
		// A constructor pattern requires the wrapper even when the payload is ignored.
		c.Variant = "constructor"
	}
	// A size and a default numeric literal give a plain bound without assuming
	// that arbitrary numbers have a total order.
	if len(s.Operands) == 1 && s.Operands[0].Role == frameworks.AsBound && !w.listBound(subject, operands) {
		c.Kind = "condition"
		// Retain a positive bound for replay on concrete numbers. The result
		// itself may be NaN, so it has no ordered complement.
		if !opposite && !negated && kind.Ordered() && len(s.Unknown)+len(s.Gaps)+len(s.Compares) == 0 &&
			s.Subject.View == "" && len(operands) == 1 && s.Operands[0].Matcher == nil && subject != nil && subject.Kind == "call" && subject.NumberKind == graph.DefaultNumber {
			c.Variant = string(kind)
		}
	}
	if len(s.Unknown) > 0 || len(s.Gaps) > 0 {
		c.Kind = "condition"
	}
	c.Operands = slices.DeleteFunc(append([]*graph.Value{subject}, operands...), func(v *graph.Value) bool { return v == nil })
	plain := !slices.ContainsFunc(s.Compares, func(by frameworks.Comparison) bool {
		return !w.plainly(by, subject) || slices.ContainsFunc(operands, func(v *graph.Value) bool { return !w.plainly(by, v) })
	})
	c.Original, c.Binding = w.writtenAs(s, subject, operands)
	hasTolerance := slices.ContainsFunc(s.Operands, func(o checks.Operand) bool { return o.Role == frameworks.AsTolerance })
	if !hasTolerance && c.Kind == "equal" && c.Variant == "" && len(operands) == 1 &&
		slices.Equal(s.Compares, []frameworks.Comparison{"deep", "ignores_absent"}) && scalarList(subject) && scalarList(operands[0]) {
		// These entries constrain contents. Extra absent entries may still pass.
		c.Kind = string(frameworks.Predicate)
	} else if (!plain || hasTolerance) && !tolerant(c, s, subject, operands) {
		c.Kind = "condition"
	}
	if (c.Kind == "equal" || c.Kind == "not_equal") && w.differentNumericTypes(s, subject, operands) {
		if c.Kind == "not_equal" {
			c.Variant = "always_true"
		}
		c.Kind = "constant"
	}
	if c.Kind == "identity" && !negated {
		if modeled, same := w.sameValue(s, subject, operands); same {
			c.Variant = "always_true"
		} else if modeled {
			c.Variant = "same_value"
		}
	}
	excludesNull(c)
}

// sameValue distinguishes the comparison from a proof of its result.
// Only direct, fully decoded scalar literals can certify agreement here.
func (w *knowledge) sameValue(s checks.Step, subject *graph.Value, operands []*graph.Value) (modeled, same bool) {
	if !slices.Contains(s.Compares, "same_value") || len(s.Unknown) != 0 || len(s.Gaps) != 0 || s.Subject.View != "" || len(operands) != 1 {
		return false, false
	}
	if len(s.Operands) != 1 || s.Operands[0].Role != frameworks.AsExpected || s.Operands[0].Matcher != nil {
		return false, false
	}
	scalar := func(n syntax.Node, v *graph.Value) bool {
		a := w.about[v]
		if !n.Valid() || n.Kind() != syntax.Literal || v == nil || v.Unknown || !a.written || a.literal == nil || !a.literal.Complete || spanOf(n) != v.Span {
			return false
		}
		return a.literal.Form == "bool" || a.literal.Form == "number" || a.literal.Form == "text"
	}
	return true, scalar(s.Subject.Node, subject) && scalar(s.Operands[0].Node, operands[0]) && *w.about[subject].literal == *w.about[operands[0]].literal
}

func requiresSameType(s checks.Step) bool {
	return (s.Kind == frameworks.Equal || s.Kind == frameworks.NotEqual) && !s.Negated && s.Subject.View == "" &&
		len(s.Unknown) == 0 && len(s.Gaps) == 0 && slices.Contains(s.Compares, "same_type")
}

// A type-sensitive assertion receives the literals separately. An ordinary
// numeric comparison can first bring both operands to the same type.
func (w *knowledge) differentNumericTypes(s checks.Step, subject *graph.Value, operands []*graph.Value) bool {
	if !requiresSameType(s) {
		return false
	}
	if subject == nil || len(operands) != 1 || operands[0] == nil {
		return false
	}
	form := func(v *graph.Value) (string, bool) {
		if !encloses(spanOf(s.At), v.Span) {
			return "", false
		}
		if w.signedNumber(v) {
			v = v.Args[0]
		}
		a := w.about[v]
		if !a.written || a.literal.Form != "number" && a.literal.Form != "imaginary" {
			return "", false
		}
		// A language's default numeric kind can have no explicit category.
		return a.literal.Number, true
	}
	x, left := form(subject)
	y, right := form(operands[0])
	return left && right && x != y
}

// writtenAs gives the operands of a step as they are written, or nothing where
// they do not match the values one by one.
func (w *knowledge) writtenAs(s checks.Step, subject *graph.Value, operands []*graph.Value) ([]string, graph.BindingMatch) {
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
			return nil, graph.BindingUnknown
		}
	}
	if values = append(values, operands...); len(nodes) != len(values) {
		return nil, graph.BindingUnknown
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
	return known.ordered || v.SizeInput() != nil || known.literal != nil && known.literal.Complete && (known.literal.Form == "number" || known.literal.Form == "text")
}

// handled says whether a call that names the test's handle acts on this test. A
// value that is certainly something else does not.
func (r *reading) handled(s checks.Step) verdict {
	for _, o := range s.Operands {
		if o.Role != frameworks.AsHandle {
			continue
		}
		v := r.valueOf(o.Node)
		switch {
		case v != nil && v.TestingHandle:
		case v != nil && r.about[v].literal != nil:
			return no
		default:
			return perhaps
		}
	}
	return yes
}

// A declared type or assignment to an existing slot can convert a literal.
// Keep the normalized value but do not infer its resulting numeric category.
func (w *walker) writtenLiteral(n syntax.Node) *graph.Value {
	l := n.Literal()
	v := w.literal(n, l)
	if v.Kind != "number" || v.Unknown {
		return v
	}
	if p := n.Parent(); w.rules.ScopeTypes == language.Decl && p.Valid() && p.Kind() == syntax.Binding &&
		(!p.Has(syntax.IsDeclares) || p.One(syntax.PartType).Valid()) {
		return v
	}
	switch l.Number {
	case "":
		v.NumberKind = graph.DefaultNumber
	case "integer":
		v.NumberKind = graph.IntegerNumber
	case "real":
		v.NumberKind = graph.RealNumber
	case "character":
		v.NumberKind = graph.CharacterNumber
	}
	return v
}
