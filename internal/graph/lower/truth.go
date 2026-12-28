package lower

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// An empty value.falsy requires boolean conditions.
func convertsTruth(falsy []string) bool { return len(falsy) != 0 }

func truthWhen(known bool, reason graph.TruthOrigin) graph.TruthOrigin {
	if known {
		return reason
	}
	return graph.NoTruth
}

// A declaration next to a test may be part of the API under test.
// Only credit declarations inside the test or its owning class.
func (w *state) declarationTruth(n syntax.Node, converts bool) graph.TruthOrigin {
	if !converts {
		return graph.NoTruth
	}
	if w.family == nil || w.current == nil {
		return graph.CurrentTruth
	}
	if within(n, w.current.Declaration) || within(n, w.current.Body) {
		return graph.ConstructedTruth
	}
	for _, scope := range w.current.Scopes {
		if scope.Node.Kind() == syntax.Class && within(n, scope.Node) {
			return graph.ConstructedTruth
		}
	}
	return graph.CurrentTruth
}

// An instance or class can define its own truth conversion.
func (w *state) objectAlwaysTruthy() bool {
	return convertsTruth(w.rules.ValueFalsy) && !slices.Contains(w.rules.OperatorUser, "truth")
}

// Optional access and coalescing reject every null tag, unlike an
// equality test against a particular literal.
const nonnull = "nonnull"

// symbols gives each operator the name that the facts use for it.
var symbols = map[syntax.Operator]string{
	syntax.OpEq: "==", syntax.OpNe: "!=", syntax.OpSame: "===", syntax.OpNotSame: "!==",
	syntax.OpLooseEq: "~=", syntax.OpLooseNe: "!~=", syntax.OpLt: "<", syntax.OpLe: "<=", syntax.OpGt: ">", syntax.OpGe: ">=",
	syntax.OpNot: "!", syntax.OpIn: "in", syntax.OpNotIn: "not in",
	syntax.OpAdd: "+", syntax.OpSub: "-", syntax.OpMul: "*", syntax.OpDiv: "/", syntax.OpMod: "%", syntax.OpAddress: "&",
}

func symbol(op syntax.Operator) string {
	if s, ok := symbols[op]; ok {
		return s
	}
	return string(op)
}

// signedNumber requires a written literal and a sign preserving its numeric kind.
func (w *knowledge) signedNumber(v *graph.Value) bool {
	if v.Kind != expressionKind || len(v.Args) != 1 || v.Name != symbol(syntax.OpNeg) && v.Name != symbol(syntax.OpPos) {
		return false
	}
	arg := v.Args[0]
	a := w.about[arg]
	if !a.written || a.literal.Form != "number" || !encloses(v.Span, arg.Span) {
		return false
	}
	preserves, _ := a.literal.UnaryPlus()
	return v.Name == symbol(syntax.OpNeg) || preserves
}

// truth says whether a value is true in a condition on this path.
func (w *state) truth(p *path, v *graph.Value) (is, known bool) {
	return truths{w, p, map[*graph.Value]answered{}}.of(v)
}

// truths reads conditions that share parts on one path, each part once.
type truths struct {
	*state
	path  *path
	known map[*graph.Value]answered
}

type answered struct{ is, known bool }

func (t truths) of(v *graph.Value) (is, known bool) {
	a, ok := t.known[v]
	if !ok {
		a.is, a.known = t.read(t.path, v)
		t.known[v] = a
	}
	return a.is, a.known
}

func (t truths) read(p *path, v *graph.Value) (is, known bool) {
	if c := p.choiceOf(v); c != nil && c.is == nil && !c.join() {
		return c.truth, true
	}
	v = t.on(p, v)
	if c := p.choiceOf(v); c != nil && c.is == nil && !c.join() {
		return c.truth, true
	}
	if lit := t.about[v].literal; lit != nil {
		return truthOf(*lit, t.rules.ValueFalsy)
	}
	if t.about[v].verdict != nil || v.Kind == expressionKind && len(v.Args) == 2 {
		if of, held := t.verdict(v); of != nil && t.differentNumericTypes(of.step, of.subject, of.operands) {
			return held == (of.step.Kind == frameworks.NotEqual), true
		}
	}
	if of := t.about[v].verdict; of != nil && len(of.checks) > 0 {
		allTrue := true
		for _, c := range of.checks {
			if c.condition == nil {
				allTrue = false
				continue
			}
			is, known := t.of(c.condition)
			if known && !is {
				return false, true
			}
			if !known {
				allTrue = false
			}
		}
		if allTrue {
			return true, true
		}
	}
	if v.Kind != expressionKind {
		return v.AlwaysTruthy(), v.AlwaysTruthy()
	}
	switch {
	case v.Name == nonnull && len(v.Args) == 1:
		l := t.literalOn(p, t.on(p, v.Args[0]))
		return l != nil && l.Form != "null", l != nil && l.Complete
	case t.signedNumber(v):
		return t.of(v.Args[0])
	case v.Name == "!" && len(v.Args) == 1:
		is, known = t.of(v.Args[0])
		return !is, known
	case composed(v):
		// The right part decides only where the left one does not.
		or := v.Name == symbol(syntax.OpOr)
		if is, known = t.of(v.Args[0]); known && is == or {
			return is, true
		}
		right, sure := t.of(v.Args[1])
		return right, sure && (known || right == or)
	case len(v.Args) == 2:
		a, b := t.on(p, v.Args[0]), t.on(p, v.Args[1])
		x, y := t.literalOn(p, a), t.literalOn(p, b)
		if x != nil && y != nil {
			return compare(v.Name, *x, *y)
		}
	}
	return false, false
}

// literalOn returns a value's known literal on path p, including the message
// text of a failure type whose language rule establishes that a single text
// argument renders verbatim under text conversion.
func (t truths) literalOn(p *path, v *graph.Value) *syntax.LiteralValue {
	if lit := t.about[v].literal; lit != nil {
		return lit
	}
	if t.freshSize(v) {
		if least, most := t.size(v.SizeInput()); least == most {
			return &syntax.LiteralValue{Form: "number", Value: strconv.Itoa(least), Complete: true}
		}
	}
	of := t.about[v].textOf
	if of == nil {
		return nil
	}
	src := t.on(p, of)
	f := t.about[src].failure
	if f == nil || f.unknown || len(f.types) != 1 || f.types[0].Outcome != resolve.External || len(f.names) != 0 {
		return nil
	}
	if !slices.Contains(t.rules.FailureTypes.TextArgument, f.types[0].FullName()) {
		return nil
	}
	val := f.value
	if val == nil {
		val = src
	}
	if val.Origin == nil || len(val.Origin.Arguments) != 1 {
		return nil
	}
	if lit := t.about[val.Origin.Arguments[0]].literal; lit != nil && lit.Complete && lit.Form == "text" {
		return lit
	}
	return nil
}

// on is what a value is on a path. The result of a call that was entered is what
// the function had.
func (w *state) on(p *path, v *graph.Value) *graph.Value {
	for v = p.on(v); w.about[v].stands != nil; {
		v = p.on(w.about[v].stands)
	}
	return v
}

// composed says that a value is a condition made of two others.
func composed(v *graph.Value) bool {
	return v.Kind == expressionKind && len(v.Args) == 2 && (v.Name == symbol(syntax.OpAnd) || v.Name == symbol(syntax.OpOr))
}

// conjunct is a condition that must hold for another one to be what a check wants.
type conjunct struct {
	holds, written *graph.Value
	source         syntax.Node
}

// conjuncts splits a condition into those that must all hold for it to be true,
// or to be false. Neither a or b holds only if both do not.
func (m *maker) conjuncts(at syntax.Node, v *graph.Value, truth bool) (out []conjunct) {
	type asked struct {
		of    *graph.Value
		truth bool
	}
	seen := map[asked]bool{{nil, true}: true, {nil, false}: true} // a part can be written once and stand in many places
	var split func(v *graph.Value, truth bool, source syntax.Node)
	split = func(v *graph.Value, truth bool, source syntax.Node) {
		if seen[asked{v, truth}] {
			return
		}
		seen[asked{v, truth}] = true
		switch not := v.Kind == expressionKind && v.Name == "!" && len(v.Args) == 1; {
		case not && composed(v.Args[0]):
			split(v.Args[0], !truth, source)
		case composed(v) && truth == (v.Name == symbol(syntax.OpAnd)):
			// For a flattened chain the left prefix splits again.
			var left, right syntax.Node
			if sides := m.about[v].sides; len(sides) >= 2 {
				if len(sides) == 2 {
					left = sides[0]
				}
				right = sides[len(sides)-1]
			}
			split(v.Args[0], truth, left)
			split(v.Args[1], truth, right)
		case truth:
			out = append(out, conjunct{v, v, source})
		case not:
			out = append(out, conjunct{v.Args[0], v, source})
		default:
			out = append(out, conjunct{m.expression(at, "!", v), v, source})
		}
	}
	source := stated(at)
	split(v, truth, source)
	if len(out) == 1 {
		// Repeated values can collapse a split back into one check.
		out[0].source = source
	}
	return out
}

// places shows a check where its condition is written, if that is in the check.
func (p conjunct) places(c *graph.Check, at syntax.Node, w state) {
	if !p.source.Valid() {
		if sides := w.about[p.written].sides; len(sides) == 2 {
			c.ExpressionHash = lifecycle.ComparisonDigest(p.written.Name, sides[0], sides[1])
		}
	}
	if c.Expr = p.written.Raw; !encloses(spanOf(at), p.written.Span) {
		return
	}
	if c.CallSite == c.Span {
		c.CallSite = p.written.Span
	}
	c.Span = p.written.Span
}

// truthOf applies the rule value.falsy to a literal.
func truthOf(l syntax.LiteralValue, falsy []string) (is, known bool) {
	if !l.Complete || l.Form != "bool" && !convertsTruth(falsy) {
		return false, false
	}
	is = true
	switch l.Form {
	case "bool":
		return l.Value == "true", true
	case "null":
		return false, true
	case "text", "bytes":
		is = l.Value != "" || !slices.Contains(falsy, "empty_text")
	case "number":
		n, err := strconv.ParseFloat(l.Value, 64)
		if err != nil {
			return false, false
		}
		is = n != 0 || !slices.Contains(falsy, "zero")
	default:
		return false, false
	}
	return is, true
}

// compare decides a comparison of two literals of one form.
func compare(op string, x, y syntax.LiteralValue) (is, known bool) {
	if !x.Complete || !y.Complete {
		return false, false
	}
	var order int
	switch {
	case x.Form != y.Form:
		return false, false
	case x.Form == "number":
		a, err := strconv.ParseFloat(x.Value, 64)
		b, err2 := strconv.ParseFloat(y.Value, 64)
		if err != nil || err2 != nil {
			return false, false
		}
		if order = cmp.Compare(a, b); order == 0 && x.Value != y.Value && math.Abs(a) >= 1<<53 {
			return false, false // more digits than the comparison sees
		}
	case x.Form == "text" || x.Form == "bool" || x.Form == "null":
		order = cmp.Compare(x.Value, y.Value)
	default:
		return false, false
	}
	switch op {
	case "==":
		return order == 0, true
	case "!=":
		return order != 0, true
	case "in":
		if x.Form == "text" {
			return strings.Contains(y.Value, x.Value), true
		}
	case "not in":
		if x.Form == "text" {
			return !strings.Contains(y.Value, x.Value), true
		}
	}
	if x.Form != "number" {
		return false, false
	}
	switch op {
	case "<":
		return order < 0, true
	case "<=":
		return order <= 0, true
	case ">":
		return order > 0, true
	case ">=":
		return order >= 0, true
	}
	return false, false
}

// mayRunUserCode says that an operator can be defined by the type of an
// operand. It may then throw.
func (w *state) mayRunUserCode(n syntax.Node, op syntax.Operator, operands ...*graph.Value) {
	if !slices.Contains(w.rules.OperatorUser, string(op)) {
		return
	}
	if slices.ContainsFunc(operands, func(v *graph.Value) bool { return w.about[v].literal == nil }) {
		w.mayLeave(leaving{by: byThrow, failure: failure{unknown: true}}, n, nil)
	}
}

// fails says that an operation of the language may not complete.
func (w *state) fails(operation string, at syntax.Node) {
	if !slices.Contains(w.rules.FailureOperations, operation) {
		return
	}
	by := byThrow
	if w.rules.FailureEffect == language.Abort {
		by = byEnd
	}
	w.mayLeave(leaving{by: by, failure: failure{unknown: true}}, at, nil)
}
