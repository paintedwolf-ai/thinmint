package engine

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

type observation struct {
	test           *graph.Test
	result         *graph.Value
	checks, others []*graph.Check
}

// Partition by evaluated binding. Repeated conversions of one input are
// comparable only while the adapter can establish the same effect epoch.
func (a *arena) observations(n *node, t *graph.Test) {
	var groups []*node
	n.Fields["observations"] = groups
	if !t.ChecksClosed() {
		incomplete(n, "observations")
	}
	if len(t.Checks) > 256 {
		incomplete(n, "observations")
		a.limited = true
		return
	}
	var all []*observation
	for _, c := range t.Checks {
		if c.Kind == "inert" || t.IsIdle(c) {
			continue
		}
		if len(c.Operands) == 0 || c.Kind == "condition" {
			incomplete(n, "observations")
			continue
		}
		v := c.Operands[0]
		var found *observation
		for _, o := range all {
			if graph.SameView(v, o.result) {
				found = o
				break
			}
		}
		if found == nil {
			found = &observation{test: t, result: v}
			all = append(all, found)
		}
		found.checks = append(found.checks, c)
	}
	for _, o := range all {
		w := a.make("Observation", o)
		for _, c := range t.Checks {
			if len(c.Operands) == 0 || !graph.SameView(c.Operands[0], o.result) {
				o.others = append(o.others, c)
			}
		}
		a.field(w, "result", o.result)
		w.Fields["checks"], w.Fields["others"] = many(a, o.checks), many(a, o.others)
		if n.Incomplete["observations"] {
			incomplete(w, "others")
		}
		if !t.Supports(o.result) {
			incomplete(w, "checks")
		}
		groups = append(groups, w)
	}
	n.Fields["observations"] = groups
}

// Other checks can constrain the same binding indirectly, through an
// expected operand, projection or alias. Treat uncertain links as unknown.
func (a *arena) isolatedResult(o *observation) query.Truth {
	v := o.result
	if v.Unknown || v.Killed || !o.test.Supports(v) || !jointPath(o.test) {
		return query.Unknown
	}
	for _, c := range o.test.Checks {
		if c.Kind == "inert" || o.test.IsIdle(c) {
			continue
		}
		if len(c.Operands) == 0 || c.Kind == "condition" {
			return query.Unknown
		}
		for i, arg := range c.Operands {
			if i == 0 && graph.SameView(arg, v) || independentSlot(arg, v) {
				continue
			}
			if graph.SameView(arg, v) {
				return query.False
			}
			// An earlier check cannot read a later call's result, even when
			// its own expression contains an opaque input.
			if v.Kind == "call" && c.Path == v.Path && c.End <= v.Start && graph.SizeOf(v) == nil {
				continue
			}
			if dep := a.depends(arg, v); dep != query.False {
				if dep == query.True {
					return query.False
				}
				return query.Unknown
			}
			if input := graph.SizeOf(v); input != nil && a.depends(arg, input) != query.False {
				return query.Unknown
			}
		}
	}
	return query.True
}
