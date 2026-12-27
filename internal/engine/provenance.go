package engine

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Independent invocations are comparable only when their inputs and the
// returned expression close over known scalars. Purity alone permits reads
// from globals, receivers and captured state.
func closedCall(op *graph.Operation) bool {
	if op == nil || op.Unknown || !op.Pure || !op.Total || op.Target == "" || len(op.Results) != 1 {
		return false
	}
	for _, arg := range op.Arguments {
		if _, ok := literal(arg); !ok {
			return false
		}
	}
	v := op.Results[0]
	if v.Unknown || len(v.Deps) != len(op.Arguments)+1 {
		return false
	}
	return scalarTree(v.Deps[len(op.Arguments)], nil, 0)
}

// Leaf identity matters here. Two similar-looking calls can observe
// different state, even if their source text is identical.
func scalarTree(v, leaf *graph.Value, depth int) bool {
	if v == nil || v.Unknown || depth > 16 {
		return false
	}
	if v == leaf {
		return true
	}
	if _, ok := literal(v); ok {
		return true
	}
	if v.Kind != "expression" || len(v.Args) == 0 || len(v.Args) > 2 {
		return false
	}
	switch v.Name {
	case "+", "-", "*", "==", "!=":
	default:
		return false
	}
	for _, arg := range v.Args {
		if !scalarTree(arg, leaf, depth+1) {
			return false
		}
	}
	return true
}

// Defaults or reordering can bind different argument lists to the same
// parameters. Only compare values in corresponding supplied positions.
func alignedInputs(x, y *graph.Operation) bool {
	if len(x.Arguments) != len(y.Arguments) {
		return false
	}
	a, b := x.Roles, y.Roles
	if a == nil || b == nil {
		return a == b
	}
	return !a.Uncertain && !b.Uncertain && slices.Equal(a.Labels, b.Labels)
}

// A normalized spelling need not identify a numeric category. In
// particular, resolving a constant can lose the type of its binding.
func sameNumberCategory(a, b *graph.Value) query.Truth {
	if a.Kind != "number" || b.Kind != "number" {
		return query.True
	}
	if a.NumberKind == graph.UnknownNumber || b.NumberKind == graph.UnknownNumber {
		return query.Unknown
	}
	return truth(a.NumberKind == b.NumberKind)
}

func matchingLiterals(c *graph.Check) query.Truth {
	if len(c.Operands) != 2 {
		return query.Unknown
	}
	typed := c.SameType || c.Kind != "equal" && c.Kind != "not_equal"
	return sameLiteral(c.Operands[0], c.Operands[1], typed)
}

func sameLiteral(x, y *graph.Value, typed bool) query.Truth {
	a, ok := literal(x)
	b, valid := literal(y)
	if !ok || !valid {
		return query.Unknown
	}
	category := sameNumberCategory(x, y)
	if category == query.Unknown {
		return query.Unknown
	}
	if !typed && category == query.False {
		if x.NumberKind == graph.IntegerNumber && y.NumberKind == graph.RealNumber ||
			y.NumberKind == graph.IntegerNumber && x.NumberKind == graph.RealNumber {
			return truth(a == b)
		}
		return query.Unknown
	}
	return truth(a == b && category == query.True)
}

func equalInputs(x, y *graph.Operation) query.Truth {
	if !alignedInputs(x, y) {
		return query.Unknown
	}
	for i, arg := range x.Arguments {
		if same := sameLiteral(arg, y.Arguments[i], true); same != query.True {
			return same
		}
	}
	return query.True
}

// A local echo can coexist with unrelated checks. Check all other uses of
// this result, including aliases, before suggesting the input as an answer.
func (a *arena) consistent(t *graph.Test, v *graph.Value, x answer) query.Truth {
	if v.Unknown || v.Kind != "call" {
		return query.Unknown
	}
	if t.Widest() > graph.VariableExtent || t.Reached(v) {
		return query.Unknown
	}
	for _, c := range t.Checks {
		for _, arg := range slices.Concat(c.Operands, c.Controls) {
			switch a.depends(arg, v) {
			case query.Unknown:
				// An opaque additional return slot represents a separate
				// binding. Replacing a scalar cannot change a sibling slot
				// or one returned by a call completed before the result.
				if independentSlot(arg, v) {
					continue
				}
				return query.Unknown
			case query.True:
				subject, p, ok := lower(c)
				if !ok || subject != v || len(c.Controls) > 0 {
					return query.Unknown
				}
				if v.Type != graph.TextType && properFragment(p, x) {
					return fragmentMembership(v, p)
				}
				if result := p.eval(x); result != query.True {
					return result
				}
			case query.False:
				// A closure defined earlier may read the result when this check calls it.
				if operandTouchesSubject(a, arg, v, false) != query.False {
					return query.Unknown
				}
			}
		}
	}
	return query.True
}

// A containment check looks for a fragment in text and for an element in a
// collection. Only a proper fragment tells the two apart.
func properFragment(p constraint, x answer) bool {
	return (p.op == "contains" || p.op == "excludes") && x.Kind == "text" && p.want.Kind == "text" &&
		x.Raw != p.want.Raw && strings.Contains(x.Raw, p.want.Raw)
}

// A proper fragment is not an element, so a collection search rejects it. An
// unestablished type leaves the meaning of the check open.
func fragmentMembership(v *graph.Value, p constraint) query.Truth {
	if p.op == "contains" && concreteValueType(v) == "collection" {
		return query.False
	}
	return query.Unknown
}

// A scalar substitution leaves earlier, independent results intact. Extra
// slots of a multi-result call are separate bindings even without a body.
func independentSlot(arg, v *graph.Value) bool {
	return arg.Kind == "slot" && arg.Origin != nil && arg.Path == v.Path && (arg.Origin == v.Origin || arg.End <= v.Start)
}

// Check whether all modeled checks run together, without an optional
// branch, exception or loop that may bypass one of them.
func jointPath(t *graph.Test) bool {
	if t.Widest() > graph.VariableExtent || len(t.Paths) == 0 || len(t.Checks) == 0 {
		return false
	}
	for _, p := range t.Paths {
		if p.Unknown || !t.IsPathSuccessful(p) || p.HasCaughtFailure() || len(p.Checks) != len(t.Checks) {
			return false
		}
	}
	for _, c := range t.Checks {
		if len(c.Controls) > 0 {
			return false
		}
	}
	return true
}
