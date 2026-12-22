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
func complementary(c *graph.Check, guard *graph.Value) query.Truth {
	if c == nil || c.Kind == "condition" {
		return query.Unknown
	}
	return establishedElsewhere(c, guard, false)
}

// establishedElsewhere decides whether the check holds wherever the guard is
// false, or wherever it is true when negated is set.
func establishedElsewhere(c *graph.Check, guard *graph.Value, negated bool) query.Truth {
	if guard == nil || guard.Unknown {
		return query.Unknown
	}
	if guard.Kind == "expression" {
		switch guard.Name {
		case "!", "not":
			if len(guard.Args) == 1 {
				return establishedElsewhere(c, guard.Args[0], !negated)
			}
		case "&&", "and", "||", "or":
			if len(guard.Args) != 2 {
				return query.Unknown
			}
			left, right := establishedElsewhere(c, guard.Args[0], negated), establishedElsewhere(c, guard.Args[1], negated)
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
			return establishesEquality(c, guard.Args, equal == negated)
		}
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
	// What an unresolved call tests is not visible.
	if guard.Origin != nil && guard.Origin.Unknown {
		return query.Unknown
	}
	if guard.Kind == "expression" {
		return aboutAnotherValue(c, guard.Args...)
	}
	return aboutAnotherValue(c, guard)
}

// establishesEquality compares the check with args being equal, or unequal.
func establishesEquality(c *graph.Check, args []*graph.Value, equal bool) query.Truth {
	if c.Kind != "equal" && c.Kind != "not_equal" || len(c.Operands) != 2 {
		return aboutAnotherValue(c, args...)
	}
	result := query.False
	for i := range args {
		subject := sameOperand(args[0], c.Operands[i])
		other := sameOperand(args[1], c.Operands[1-i])
		both := kleeneAnd(subject, other)
		if both == query.True {
			return truth(equal == (c.Kind == "equal"))
		}
		result = kleeneOr(result, both)
		if equal && c.Kind == "not_equal" && (subject == query.True && distinctLiterals(args[1], c.Operands[1-i]) || other == query.True && distinctLiterals(args[0], c.Operands[i])) {
			return query.True
		}
	}
	return result
}

// distinctLiterals also counts null, which literal leaves out.
func distinctLiterals(a, b *graph.Value) bool {
	left, ok := literal(a)
	right, valid := literal(b)
	return ok && valid && left != right || ok && b != nil && b.Kind == "null" || valid && a != nil && a.Kind == "null"
}

// A guard over other values says nothing about the checked one. One that
// reads the checked value in another way may still settle it.
func aboutAnotherValue(c *graph.Check, args ...*graph.Value) query.Truth {
	for _, arg := range args {
		if arg == nil || arg.Unknown {
			return query.Unknown
		}
		if _, ok := literal(arg); ok || arg.Kind == "null" {
			continue
		}
		for _, operand := range c.Operands {
			if sameOperand(arg, operand) != query.False {
				return query.Unknown
			}
		}
	}
	return query.False
}

func sameOperand(a, b *graph.Value) query.Truth {
	if a == nil || b == nil {
		return query.Unknown
	}
	if a == b {
		return query.True
	}
	if a.Unknown || b.Unknown {
		return query.Unknown
	}
	if a.Kind == "null" || b.Kind == "null" {
		if a.Kind == b.Kind {
			return query.True
		}
	}
	left, ok := literal(a)
	right, valid := literal(b)
	if ok && valid {
		return truth(left == right)
	}
	if ok || valid {
		return query.False
	}
	if a.Key() == b.Key() {
		// Separate reads or calls may still yield one value.
		return query.Unknown
	}
	return query.False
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
