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
	var gap query.Omission
	partial := c.Kind == "condition" || len(roots) == 0
	queue := slices.Clone(roots)
	for len(queue) > 0 {
		if a.edges >= 65536 || len(seen) >= 4096 {
			a.sliceLimit = true
			gap = query.SliceBound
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
			gap = query.SliceBound
			break
		}
		queue = append(queue, v.Deps...)
		if !slices.Equal(v.Deps, v.Args) {
			queue = append(queue, v.Args...)
		}
	}
	n.Fields["values"], n.Fields["leaves"], n.Fields["operations"] = values, leaves, operations
	if partial {
		gap |= query.Partial
	}
	n.Mark(gap, "values", "leaves", "operations")
	return n
}
