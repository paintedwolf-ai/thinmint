package engine

import "github.com/paintedwolf-ai/thinmint/internal/graph"

// A spread expression is a dependency, but its elements are the arguments.
// Keep the other inputs when their positions are known.
func supplied(n *node, op *graph.Operation, inputs []*graph.Value) []*graph.Value {
	if op == nil || op.Roles == nil || !op.Roles.Uncertain {
		return inputs
	}
	incomplete(n, "arguments")
	if len(inputs) != len(op.Roles.Labels) {
		return nil
	}
	var known []*graph.Value
	for i, role := range op.Roles.Labels {
		if role != "*" && role != "**" {
			known = append(known, inputs[i])
		}
	}
	return known
}

// Preserve evaluation order and one entry per binding even when several
// operations share an argument.
func (a *arena) callBindings(n *node, t *graph.Test) (args, results []*node) {
	seen := map[*graph.Value]bool{}
	for _, op := range t.Operations {
		for _, v := range supplied(n, op, op.Arguments) {
			if v != nil && !seen[v] {
				seen[v] = true
				args = append(args, a.wrap(v))
			}
		}
	}
	clear(seen)
	for _, op := range t.Operations {
		for _, v := range op.Results {
			if v != nil && !seen[v] {
				seen[v] = true
				results = append(results, a.wrap(v))
			}
		}
	}
	return args, results
}
