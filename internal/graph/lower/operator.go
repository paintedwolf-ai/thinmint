package lower

import (
	"math"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// operators evaluates the operators of an expression.
type operators struct{ *walker }

func (w operators) operator(n syntax.Node, target *writeLocation) *graph.Value {
	ops, operands := n.Ops(), n.All(syntax.PartOperands)
	if len(operands) == 1 && ops[0] == syntax.OpAddress {
		if !slices.Contains(w.rules.OperatorUser, string(syntax.OpDereference)) && !slices.Contains(w.rules.OperatorUser, string(syntax.OpAddress)) {
			if inner := operands[0]; inner.Kind() == syntax.OperatorNode && len(inner.Ops()) == 1 && inner.Ops()[0] == syntax.OpDereference {
				if ptr := inner.One(syntax.PartOperands); ptr.Valid() {
					pv := w.value(ptr)
					if pv == nil {
						return nil
					}
					if w.about[pv].address != nil {
						return pv
					}
					v := w.unary(inner, syntax.OpDereference, pv)
					if v == nil {
						return nil
					}
					return w.address(n, inner, v, nil)
				}
			}
		}
		var indexed *graph.Value
		v := evaluation{walker: w.walker, indexed: &indexed}.valueAt(operands[0])
		if v == nil {
			return nil
		}
		return w.address(n, operands[0], v, indexed)
	}
	left := w.value(operands[0])
	if left == nil {
		return nil
	}
	if len(operands) == 1 {
		if target != nil && ops[0] == syntax.OpDereference {
			target.object = left
		}
		return w.unary(n, ops[0], left)
	}
	switch ops[0] {
	case syntax.OpAnd, syntax.OpOr, syntax.OpCoalesce:
		for i, right := range operands[1:] {
			left = w.shortCircuit(ops[min(i, len(ops)-1)], n, left, func() *graph.Value { return w.value(right) }, operands[:i+2]...)
			if left == nil {
				return nil
			}
		}
		return left
	}
	if len(operands) == 2 {
		right := w.value(operands[1])
		if ops[0] == syntax.OpEq || ops[0] == syntax.OpNe {
			left, right = w.asks(operands[0], left), w.asks(operands[1], right)
		}
		return w.writtenPair(n, ops[0], operands, left, right)
	}
	return w.chain(n, ops, operands, left)
}

func (w operators) writtenPair(n syntax.Node, op syntax.Operator, sides []syntax.Node, left, right *graph.Value) *graph.Value {
	if op == syntax.OpIn || op == syntax.OpNotIn {
		w.requestElements(right)
	}
	v := w.binary(n, op, left, right)
	if v != nil {
		w.recordSides(v, sides)
	}
	return v
}

func (w operators) recordSides(v *graph.Value, sides []syntax.Node) {
	known := w.about[v]
	known.sides = sides
	w.about[v] = known
}

// chain is a comparison such as a < b < c. Each operand is evaluated at most
// once, and the first comparison that is false ends it.
func (w operators) chain(n syntax.Node, ops []syntax.Operator, operands []syntax.Node, left *graph.Value) *graph.Value {
	right := w.value(operands[1])
	value := w.writtenPair(n, ops[0], operands[:2], left, right)
	for i := 2; i < len(operands) && value != nil; i++ {
		before := right
		value = w.shortCircuit(syntax.OpAnd, n, value, func() *graph.Value {
			right = w.value(operands[i])
			return w.writtenPair(n, ops[min(i-1, len(ops)-1)], operands[i-1:i+1], before, right)
		})
	}
	return value
}

func (w operators) unary(n syntax.Node, op syntax.Operator, v *graph.Value) *graph.Value {
	switch op {
	case syntax.OpPos:
		if failure := w.plusFailure(v); failure != "" {
			if w.now.live() {
				w.leave(leaving{by: byThrow, failure: raised(failure)}, n)
			}
			return nil
		}
	case syntax.OpVoid:
		return w.undefined(n)
	case syntax.OpPropagate:
		return w.propagate(n, v)
	case syntax.OpDereference:
		if to := w.pointee(v); to != v {
			return to
		}
		return w.memberOf(n, v, "*")
	}
	w.mayRunUserCode(n, op, v)
	return w.expression(n, symbol(op), v)
}

// Numeric negation preserves the operand kind. A conversion can throw
// even when its operand came from a name outside the current check.
func (w operators) plusFailure(v *graph.Value) string {
	for v != nil && !v.Unknown {
		if literal := w.about[v].literal; literal != nil {
			_, failure := literal.UnaryPlus()
			return failure
		}
		if v.Kind != expressionKind || v.Name != symbol(syntax.OpNeg) || len(v.Args) != 1 {
			break
		}
		w.cost.Work++
		if w.overBudget() {
			break
		}
		v = v.Args[0]
	}
	return ""
}

// address is a pointer to a variable, or to a value that has no name.
func (w *state) address(n, operand syntax.Node, v, indexed *graph.Value) *graph.Value {
	out := w.expression(n, symbol(syntax.OpAddress), v)
	if w.namedRecord(v) {
		// The address follows the live slot. Args retains the initializer.
		out.Deps = nil
	}
	if indexed != nil {
		// The pointee slot must inherit the backing loss on creation.
		w.linkView(indexed, out)
		if operand.Kind() == syntax.Member {
			// The address selects a field inside an element, not its slot.
			w.someOf[out] = indexed
		}
	}
	to := w.memberSlot(out, "*")
	b := resolve.Binding{}
	if operand.Kind() == syntax.Name {
		b = w.Identity(operand).Binding
	}
	if b != (resolve.Binding{}) {
		to = w.slotOf(b)
		to.frame.share()
	} else {
		w.put(w.now.env, to, v)
		// A later store through this detached address can change the field.
		if s := w.readFrom; indexed == nil && operand.Kind() == syntax.Member && s != nil && w.namedRecord(s.object) {
			spread{w}.lose(s, out)
		}
	}
	known := w.about[v]
	w.about[out] = about{address: to, instance: known.instance, failure: known.failure, from: known.from}
	return out
}

func (w operators) binary(n syntax.Node, op syntax.Operator, left, right *graph.Value) *graph.Value {
	if left == nil || right == nil {
		return nil
	}
	switch op {
	case syntax.OpDiv, syntax.OpFloorDiv, syntax.OpMod:
		switch is, known := zero(w.about[right].literal); {
		case known && is && w.isInteger(left) && w.isInteger(right) && slices.Contains(w.rules.FailureOperations, "divide") && w.rules.FailureEffect != language.Abort:
			w.leave(leaving{by: byThrow, failure: raised(w.rules.FailureTypes.Division)}, n)
			return nil
		case !known || is:
			w.fails("divide", n)
		}
	case syntax.OpAdd, syntax.OpSub, syntax.OpMul:
		w.fails("overflow", n)
	}
	w.mayRunUserCode(n, op, left, right)
	if op == syntax.OpEq || op == syntax.OpNe {
		return w.equality(n, op, left, right)
	}
	v := w.expression(n, symbol(op), left, right)
	switch op {
	case syntax.OpAdd, syntax.OpSub, syntax.OpMul, syntax.OpDiv, syntax.OpMod:
		if left.Type == right.Type && (left.Type == "number" || op == syntax.OpAdd && left.Type == "text") {
			v.Type = left.Type
		} else if op == syntax.OpMul {
			if list, count, ok := w.repetition(left, right); ok && sequenceLiteral(list) {
				l, m := w.size(list)
				if least, ok := mulNonNeg(l, count); ok {
					most := -1
					if m >= 0 {
						most, ok = mulNonNeg(m, count)
					}
					if ok {
						known := w.about[v]
						known.sized = &extents{least, most}
						w.about[v] = known
					}
				}
			}
		}
	}
	return v
}

// repetition requires built-in operands on both sides. A user-defined
// multiplier can implement the reflected operation and return another type.
func (w *knowledge) repetition(left, right *graph.Value) (sequence *graph.Value, count int, ok bool) {
	if w.isInteger(left) {
		left, right = right, left
	}
	text := w.about[left].literal
	if (sequenceLiteral(left) || text != nil && text.Form == "text") && w.isInteger(right) {
		if n, good := w.whole(right); good && n >= 0 {
			return left, n, true
		}
	}
	return nil, 0, false
}

func mulNonNeg(a, b int) (int, bool) {
	if a < 0 || b < 0 {
		return 0, false
	}
	if a == 0 || b == 0 {
		return 0, true
	}
	if a > math.MaxInt/b {
		return 0, false
	}
	return a * b, true
}

// isInteger says that a value is certainly a whole-number literal. A division
// of anything else by zero need not fail: a text can be a format, a fraction
// can become infinite, and a user type does what its operator defines.
func (w *knowledge) isInteger(v *graph.Value) bool {
	if l := w.about[v].literal; l == nil || l.Number != "integer" {
		return false
	}
	_, ok := w.whole(v)
	return ok
}

func zero(l *syntax.LiteralValue) (is, known bool) {
	if l == nil || l.Form != "number" {
		return false, false
	}
	is, known = truthOf(*l, []string{"zero"})
	return !is, known
}

// propagate leaves the function with a failure, or has the value without it.
func (w operators) propagate(n syntax.Node, v *graph.Value) *graph.Value {
	failed, passed := w.split(w.expression(n, "failed", v))
	w.now = failed
	w.sometimes(func() { w.leave(leaving{by: byReturn, to: w.frame.target, value: v}, n) })
	w.now = passed
	return w.memberOf(n, v, "value")
}

func (w operators) undefined(n syntax.Node) *graph.Value {
	return w.literal(n, syntax.LiteralValue{Form: "null", Value: "undefined", Complete: true})
}

// skipsNull ends an access chain where an optional part finds null.
func (w operators) skipsNull(n syntax.Node, object *graph.Value) {
	if !n.Has(syntax.IsOptional) || len(w.chains) == 0 {
		return
	}
	present, absent := w.split(w.expression(n, nonnull, object))
	w.now = absent
	w.depart(leaving{by: byBreak, to: w.chains[len(w.chains)-1], exit: &graph.Exit{Kind: byBreak}}) // inside an expression it is no fact
	w.now = present
}

// optionalChain evaluates a whole access chain that has an optional part.
func (w operators) optionalChain(n syntax.Node, run func() *graph.Value) *graph.Value {
	base, result := w.fork(), w.temporary()
	to := &target{node: n, frame: w.frame}
	w.chains = append(w.chains, to)
	w.set(result, w.undefined(n))
	out := w.exits(func() { w.sometimes(func() { w.set(result, run()) }) })
	w.chains = w.chains[:len(w.chains)-1]
	w.take(base, out, func(l *leaving) bool { return l.to == to })
	return w.now.env.get(result)
}

// links gives the part of an access chain that a node continues.
func links(n syntax.Node) syntax.Node {
	switch n.Kind() {
	case syntax.Member, syntax.Index:
		return n.One(syntax.PartObject)
	case syntax.Call:
		return n.One(syntax.PartCallee)
	case syntax.Conversion:
		if n.Attr(syntax.AttrForm) == "present" {
			return n.One(syntax.PartValue)
		}
	}
	return syntax.Node{}
}

// skipsSome says that a node is a whole access chain with an optional part.
func skipsSome(n syntax.Node) bool {
	next := links(n)
	if !next.Valid() || links(n.Parent()) == n && !n.Has(syntax.IsClosed) {
		return false
	}
	for top := n; n.Valid() && (n == top || !n.Has(syntax.IsClosed)); n = links(n) {
		if n.Has(syntax.IsOptional) {
			return true
		}
	}
	return false
}
