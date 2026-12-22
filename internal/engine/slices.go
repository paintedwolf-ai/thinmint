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
}

func (a *arena) project(c *graph.Check, roots []*graph.Value) *node {
	n := a.make("Slice", &projection{c})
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

// complementary reports a guard written as the negation of the assertion.
// The other branch then establishes the checked relation (for example,
// err == nil). False says nothing about what the other branch establishes.
func complementary(c *graph.Check, guard *graph.Value) query.Truth {
	if c == nil || guard == nil || c.Kind == "condition" || guard.Unknown {
		return query.Unknown
	}
	negated := false
	for guard.Kind == "expression" && guard.Name == "!" && len(guard.Args) == 1 && guard.Args[0] != nil {
		guard, negated = guard.Args[0], !negated
	}
	if guard.Kind != "expression" || len(guard.Args) != 2 || len(c.Operands) != 2 {
		return query.False
	}
	unequal := guard.Name == "!=" || guard.Name == "!=="
	if !unequal && guard.Name != "==" && guard.Name != "===" {
		return query.False
	}
	if unequal != negated != (c.Kind == "equal") || c.Kind != "equal" && c.Kind != "not_equal" {
		return query.False
	}
	for i, arg := range guard.Args {
		other := c.Operands[i]
		if arg == nil || other == nil || arg.Unknown || other.Unknown {
			return query.Unknown
		}
		if arg == other || arg.Kind == "null" && other.Kind == "null" {
			continue
		}
		left, ok := literal(arg)
		right, valid := literal(other)
		if !ok || !valid || left != right {
			return query.False
		}
	}
	return query.True
}
