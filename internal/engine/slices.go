package engine

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Each projection retains the graph's original object identities. A known
// edge survives an opaque call, but absence beyond that call cannot be proved.
type projection struct {
	check *graph.Check
	part  string
}

func (a *arena) project(c *graph.Check, part string, roots []*graph.Value) *node {
	n := a.make("Slice", &projection{c, part})
	var values, operations, leaves []*node
	seen := map[*graph.Value]bool{}
	ops := map[*graph.Operation]bool{}
	partial := c.Kind == "condition" || len(roots) == 0
	queue := slices.Clone(roots)
	for len(queue) > 0 {
		if a.edges >= 65536 || len(seen) >= 4096 {
			a.sliceLimit = true
			partial = true
			break
		}
		a.edges++
		v := queue[0]
		queue = queue[1:]
		if v == nil {
			partial = true
			continue
		}
		if seen[v] {
			continue
		}
		seen[v] = true
		item := a.wrap(v)
		values = append(values, item)
		if v.Unknown {
			partial = true
		}
		if op := v.Origin; op != nil {
			if op.Unknown {
				partial = true
			}
			if !ops[op] {
				operations = append(operations, a.wrap(op))
				ops[op] = true
			}
		}
		if len(v.Args)+len(v.Deps) == 0 {
			leaves = append(leaves, item)
		}
		if len(queue)+len(v.Deps)+len(v.Args) > 65536 {
			a.sliceLimit = true
			partial = true
			break
		}
		queue = append(queue, v.Deps...)
		if !slices.Equal(v.Deps, v.Args) {
			queue = append(queue, v.Args...)
		}
	}
	n.Fields["values"], n.Fields["leaves"], n.Fields["operations"] = values, leaves, operations
	if partial {
		incomplete(n, "values", "leaves", "operations")
	}
	return n
}

// When a guard is the negation of the assertion, taking the other branch
// already establishes the checked relation (for example, err == nil).
func (a *arena) complementary(c *graph.Check, guard *graph.Value) query.Truth {
	if c == nil || c.Kind == "condition" {
		return query.Unknown
	}
	return a.establishedElsewhere(c, guard, false)
}

// establishedElsewhere decides whether the check holds wherever the guard is
// false, or wherever it is true when negated is set.
func (a *arena) establishedElsewhere(c *graph.Check, guard *graph.Value, negated bool) query.Truth {
	if guard == nil || guard.Unknown {
		return query.Unknown
	}
	if guard.Kind == "expression" {
		switch guard.Name {
		case "!", "not":
			if len(guard.Args) == 1 {
				return a.establishedElsewhere(c, guard.Args[0], !negated)
			}
		case "&&", "and", "||", "or":
			if len(guard.Args) != 2 {
				return query.Unknown
			}
			left, right := a.establishedElsewhere(c, guard.Args[0], negated), a.establishedElsewhere(c, guard.Args[1], negated)
			// Both operands of a false disjunction are false. A false
			// conjunction identifies neither.
			if (guard.Name == "||" || guard.Name == "or") != negated {
				return kleeneOr(left, right)
			}
			return kleeneAnd(left, right)
		case "==", "===", "!=", "!==", "is", "is not":
			if len(guard.Args) != 2 {
				return query.Unknown
			}
			equal := guard.Name == "==" || guard.Name == "===" || guard.Name == "is"
			return a.establishesEquality(c, guard.Args, equal == negated)
		}
		return a.unrelated(c, false, guard.Args...)
	}
	for _, operand := range c.Operands {
		if operand == guard {
			switch c.Kind {
			case "truthy":
				return truth(negated)
			case "falsy":
				return truth(!negated)
			}
			return query.Unknown
		}
	}
	// A falsy call result may be null. A name may only ever be empty or zero.
	root := projectionRoot(guard)
	return a.unrelated(c, !negated && root != nil && root.Kind == "call", guard)
}

// establishesEquality compares the check with args being equal, or unequal.
func (a *arena) establishesEquality(c *graph.Check, args []*graph.Value, equal bool) query.Truth {
	if (c.Kind == "equal" || c.Kind == "not_equal") && len(c.Operands) == 2 {
		wantEqual := c.Kind == "equal"
		for i := range args {
			for j := range c.Operands {
				if !sameOperand(args[i], c.Operands[j]) {
					continue
				}
				known, checked := args[1-i], c.Operands[1-j]
				if sameOperand(known, checked) {
					return truth(equal == wantEqual)
				}
				if distinctLiterals(known, checked) {
					if equal {
						return truth(!wantEqual)
					}
					if known.Kind != "bool" {
						return query.False
					}
				}
			}
		}
	}
	null := equal && slices.ContainsFunc(args, func(v *graph.Value) bool { return v != nil && v.Kind == "null" })
	return a.unrelated(c, null, args...)
}

func sameOperand(x, y *graph.Value) bool {
	if x == nil || y == nil || x.Unknown || y.Unknown {
		return false
	}
	left, ok := literal(x)
	right, valid := literal(y)
	return x == y || x.Kind == "null" && y.Kind == "null" || ok && valid && left == right
}

// distinctLiterals also counts null, which literal leaves out.
func distinctLiterals(x, y *graph.Value) bool {
	left, ok := literal(x)
	right, valid := literal(y)
	return ok && valid && left != right || ok && y != nil && y.Kind == "null" || valid && x != nil && x.Kind == "null"
}

// unrelated reports False when the check is proven to need more than the
// other branch supplies, and Unknown otherwise. Names, parameters and
// unresolved calls prove nothing by themselves. With null set, the other
// branch admits null for the guard, and a check on a part of it then fails.
func (a *arena) unrelated(c *graph.Check, null bool, guards ...*graph.Value) query.Truth {
	for i, operand := range c.Operands {
		if operand == nil || operand.Unknown {
			continue
		}
		if null && requiresValue(c, i) && slices.ContainsFunc(guards, func(g *graph.Value) bool {
			return g != nil && g != operand && (projects(operand, g) || graph.MessageOf(operand, g))
		}) {
			return query.False
		}
		free := true
		for j, other := range c.Operands {
			free = free && (i == j || other != nil && !other.Unknown && !a.mayUse(other, operand) && !a.mayUse(operand, other))
		}
		if free && a.leavesFree(operand, guards) {
			return query.False
		}
	}
	return query.Unknown
}

// leavesFree reports that the operand is part of a call result that can take
// any value whatever the guards read. Another part of the same result leaves
// this one free. A source outside the result does so only when the call is
// known production code.
func (a *arena) leavesFree(operand *graph.Value, guards []*graph.Value) bool {
	result := projectionRoot(operand)
	if result == nil || result.Kind != "call" || result.Origin == nil {
		return false
	}
	seen := map[*graph.Value]bool{}
	for todo := slices.Clone(guards); len(todo) > 0; {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if v == nil || v.Unknown || len(seen) >= 4096 {
			return false
		}
		if seen[v] {
			continue
		}
		seen[v] = true
		if projectionRoot(v) == result {
			if !disjointProjections(v, operand) {
				return false
			}
			continue
		}
		// A second call to the same function may repeat the first result.
		if v.Origin != nil && (v.Origin.Unknown || v.Origin.Target == result.Origin.Target) {
			return false
		}
		if _, ok := literal(v); ok || v.Kind == "null" {
			continue
		}
		if !result.Origin.Production {
			return false
		}
		todo = append(todo, a.incoming[v]...)
	}
	return true
}

// requiresValue reports that the check fails when the operand is missing.
func requiresValue(c *graph.Check, operand int) bool {
	switch c.Kind {
	case "truthy":
		return true
	case "equal", "contains":
		if len(c.Operands) == 2 {
			_, ok := literal(c.Operands[1-operand])
			return ok
		}
	}
	return false
}

func projectionRoot(v *graph.Value) *graph.Value {
	for v != nil {
		base := graph.ProjectionBase(v)
		if base == nil {
			return v
		}
		v = base
	}
	return nil
}

func projects(v, base *graph.Value) bool {
	for ; v != nil; v = graph.ProjectionBase(v) {
		if v == base {
			return true
		}
	}
	return false
}

// disjointProjections compares two paths from one result. They are disjoint
// once they select different names or different literal indexes.
func disjointProjections(x, y *graph.Value) bool {
	left, right := projectionPath(x), projectionPath(y)
	for i := range min(len(left), len(right)) {
		if left[i] == right[i] {
			continue
		}
		if left[i].Kind == "member" && right[i].Kind == "member" {
			if left[i].Name == right[i].Name {
				continue
			}
			return true
		}
		if left[i].Kind != right[i].Kind {
			return false
		}
		a, ok := literal(left[i].Args[1])
		b, valid := literal(right[i].Args[1])
		if !ok || !valid {
			return false
		}
		if a != b {
			return true
		}
	}
	return false
}

func projectionPath(v *graph.Value) (path []*graph.Value) {
	for ; graph.ProjectionBase(v) != nil; v = graph.ProjectionBase(v) {
		path = append(path, v)
	}
	slices.Reverse(path)
	return path
}

func kleeneAnd(a, b query.Truth) query.Truth {
	switch {
	case a == query.False || b == query.False:
		return query.False
	case a == query.Unknown || b == query.Unknown:
		return query.Unknown
	}
	return query.True
}

func kleeneOr(a, b query.Truth) query.Truth {
	switch {
	case a == query.True || b == query.True:
		return query.True
	case a == query.Unknown || b == query.Unknown:
		return query.Unknown
	}
	return query.False
}
