package lower

import (
	"cmp"
	"math"
	"slices"
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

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

// maxTruthSplits caps the total number of case-splits in bothArmsAgree across
// one truth query so independent or nested guarded values cannot recurse
// without bound or enumerate exponentially.
const maxTruthSplits = 8

// truth says whether a value is true in a condition on this path.
func (w *state) truth(p *path, v *graph.Value) (is, known bool) {
	return w.newTruths(p, nil).of(v)
}

func (w *state) newTruths(p *path, assumed map[*graph.Value]bool) truths {
	budget := maxTruthSplits
	return truths{
		state:   w,
		path:    p,
		known:   map[*graph.Value]answered{},
		assumed: assumed,
		budget:  &budget,
	}
}

// truths reads conditions that share parts on one path, each part once.
type truths struct {
	*state
	path    *path
	known   map[*graph.Value]answered
	assumed map[*graph.Value]bool
	budget  *int
}

type answered struct{ is, known bool }

func (t truths) of(v *graph.Value) (is, known bool) {
	if is, ok := t.assumed[v]; ok {
		return is, true
	}
	if a, ok := t.known[v]; ok {
		return a.is, a.known
	}
	t.known[v] = answered{}
	var a answered
	a.is, a.known = t.read(t.path, v)
	t.known[v] = a
	return a.is, a.known
}

func (t truths) read(p *path, v *graph.Value) (is, known bool) {
	if c := p.choiceOf(v); c != nil && c.is == nil && !c.join() {
		return c.truth, true
	}
	v = t.on(p, v)
	if v == nil {
		return false, false
	}
	if c := p.choiceOf(v); c != nil && c.is == nil && !c.join() {
		return c.truth, true
	}
	if g := t.about[v].guarded; g != nil {
		if a, ka := t.of(g.thenVal); ka {
			if b, kb := t.of(g.elseVal); kb && a == b {
				return a, true
			}
		}
		return false, false
	}
	if of := t.about[v].verdict; of != nil && of.step.Kind == frameworks.Type {
		if is, known := t.instanceOf(p, of); known {
			return is, true
		}
	}
	if lit := t.about[v].literal; lit != nil {
		return truthOf(*lit, t.rules.ValueFalsy)
	}
	if v.Kind != expressionKind {
		return v.AlwaysTruthy, v.AlwaysTruthy
	}
	switch {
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
		if g := t.about[a].guarded; g != nil {
			if is, known := t.bothArmsAgree(p, v, g.cond); known {
				return is, true
			}
		} else if g := t.about[b].guarded; g != nil {
			if is, known := t.bothArmsAgree(p, v, g.cond); known {
				return is, true
			}
		}
		if v.Name == "===" || v.Name == "!==" {
			if is, known := t.sameIdentity(a, b, v.Name == "==="); known {
				return is, true
			}
		}
		x, y := t.about[a].literal, t.about[b].literal
		if x != nil && y != nil {
			return compare(v.Name, *x, *y)
		}
	}
	return false, false
}

// bothArmsAgree reports whether expr evaluates to the same known truth value
// regardless of whether cond is true or false. Assumed conditions accumulate
// monotonically and total splits across the query are capped by budget.
func (t truths) bothArmsAgree(p *path, expr, cond *graph.Value) (is, known bool) {
	if _, already := t.assumed[cond]; already {
		return false, false
	}
	if t.budget == nil || *t.budget <= 0 {
		return false, false
	}
	*t.budget--
	with := func(val bool) truths {
		next := make(map[*graph.Value]bool, len(t.assumed)+1)
		for k, v := range t.assumed {
			next[k] = v
		}
		next[cond] = val
		return truths{
			state:   t.state,
			path:    p,
			known:   map[*graph.Value]answered{},
			assumed: next,
			budget:  t.budget,
		}
	}
	tTrue, kTrue := with(true).of(expr)
	if !kTrue {
		return false, false
	}
	tFalse, kFalse := with(false).of(expr)
	if kFalse && tTrue == tFalse {
		return tTrue, true
	}
	return false, false
}

// sameIdentity evaluates === / !== for null and bool singletons.
func (t truths) sameIdentity(a, b *graph.Value, eq bool) (is, known bool) {
	if a == nil || b == nil {
		return false, false
	}
	aNull := t.about[a].literal != nil && t.about[a].literal.Form == "null"
	bNull := t.about[b].literal != nil && t.about[b].literal.Form == "null"
	if aNull && bNull {
		return eq, true
	}
	nonNull := func(v *graph.Value) bool {
		if v == nil || v.Unknown {
			return false
		}
		if lit := t.about[v].literal; lit != nil && lit.Form != "null" {
			return true
		}
		if form := t.about[v].literalForm; form != "" && form != "null" {
			return true
		}
		return v.AlwaysTruthy || v.Kind == collectionKind || t.about[v].instance != nil
	}
	if aNull && nonNull(b) || bNull && nonNull(a) {
		return !eq, true
	}
	if al, bl := t.about[a].literal, t.about[b].literal; al != nil && bl != nil && al.Form == "bool" && bl.Form == "bool" {
		return (al.Value == bl.Value) == eq, true
	}
	return false, false
}

// on resolves v on p through path choices, call results, and guarded values.
func (t truths) on(p *path, v *graph.Value) *graph.Value {
	for step := 0; v != nil && step < 16; step++ {
		next := p.on(v)
		if stands := t.about[next].stands; stands != nil {
			next = stands
		} else if g := t.about[next].guarded; g != nil {
			if is, known := t.of(g.cond); known {
				if is {
					next = g.thenVal
				} else {
					next = g.elseVal
				}
			}
		}
		if next == v {
			break
		}
		v = next
	}
	return v
}

// on is what a value is on a path. The result of a call that was entered is what
// the function had.
func (w *state) on(p *path, v *graph.Value) *graph.Value {
	return w.newTruths(p, nil).on(p, v)
}

// composed says that a value is a condition made of two others.
func composed(v *graph.Value) bool {
	return v.Kind == expressionKind && len(v.Args) == 2 && (v.Name == symbol(syntax.OpAnd) || v.Name == symbol(syntax.OpOr))
}

// conjunct is a condition that must hold for another one to be what a check wants.
type conjunct struct{ holds, written *graph.Value }

// conjuncts splits a condition into those that must all hold for it to be true,
// or to be false. Neither a or b holds only if both do not.
func (m *maker) conjuncts(at syntax.Node, v *graph.Value, truth bool) (out []conjunct) {
	type asked struct {
		of    *graph.Value
		truth bool
	}
	seen := map[asked]bool{{nil, true}: true, {nil, false}: true} // a part can be written once and stand in many places
	var split func(v *graph.Value, truth bool)
	split = func(v *graph.Value, truth bool) {
		if seen[asked{v, truth}] {
			return
		}
		seen[asked{v, truth}] = true
		switch not := v.Kind == expressionKind && v.Name == "!" && len(v.Args) == 1; {
		case not && composed(v.Args[0]):
			split(v.Args[0], !truth)
		case composed(v) && truth == (v.Name == symbol(syntax.OpAnd)):
			split(v.Args[0], truth)
			split(v.Args[1], truth)
		case truth:
			out = append(out, conjunct{v, v})
		case not:
			out = append(out, conjunct{v.Args[0], v})
		default:
			out = append(out, conjunct{m.expression(at, "!", v), v})
		}
	}
	split(v, truth)
	return out
}

// places shows a check where its condition is written, if that is in the check.
func (p conjunct) places(c *graph.Check, at syntax.Node, w state) {
	if c.Expr = p.written.Raw; !encloses(w.span(at), p.written.Span) {
		return
	}
	if c.CallSite == c.Span {
		c.CallSite = p.written.Span
	}
	c.Span = p.written.Span
}

// truthOf applies the rule value.falsy to a literal.
func truthOf(l syntax.LiteralValue, falsy []string) (is, known bool) {
	if !l.Complete {
		return false, false
	}
	is = true
	switch l.Form {
	case "bool":
		return l.Value == "true", true
	case "null":
		return false, true
	case "text", "bytes":
		is = !(l.Value == "" && slices.Contains(falsy, "empty_text") || l.Value == "0" && slices.Contains(falsy, "zero_text"))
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
