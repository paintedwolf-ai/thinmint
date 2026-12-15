package engine

import (
	"slices"

	"github.com/paintedwolf-ai/thin/internal/graph"
	"github.com/paintedwolf-ai/thin/internal/query"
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

func equalInputs(x, y *graph.Operation) query.Truth {
	if len(x.Arguments) != len(y.Arguments) {
		return query.False
	}
	for i, arg := range x.Arguments {
		l, ok := literal(arg)
		r, valid := literal(y.Arguments[i])
		if !ok || !valid {
			return query.Unknown
		}
		if l != r {
			return query.False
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
				if result := p.eval(x); result != query.True {
					return result
				}
			}
		}
	}
	return query.True
}

// A unique integer satisfying several bounds is already pinned down.
func alternatives(t *graph.Test, v *graph.Value) query.Truth {
	d, ok := requirements(t)
	if !ok || d.subject != v {
		return query.Unknown
	}
	var first answer
	for _, x := range candidates(d) {
		if d.replay(x) != query.True {
			continue
		}
		if first.Kind == "" {
			first = x
		} else if x != first {
			return query.True
		}
	}
	return query.Unknown
}

// Index supported constraints by resolved production definition, independently
// of argument shape. An opposite boundary in a sibling test refutes a constant.
func fileDomains(tests []*graph.Test) map[string][]domain {
	out := map[string][]domain{}
	for _, t := range tests {
		if t.Skipped {
			continue
		}
		for _, c := range t.Checks {
			d, ok := requirements(&graph.Test{Checks: []*graph.Check{c}})
			if !ok {
				continue
			}
			op := d.subject.Origin
			if op == nil || !op.Production || op.Target == "" || len(out[op.Target]) > 128 {
				continue
			}
			mandatory := true
			for _, path := range t.Paths {
				if path.Unknown || path.CaughtFailure || !slices.Contains(path.Checks, c) {
					mandatory = false
					break
				}
			}
			if mandatory {
				out[op.Target] = append(out[op.Target], d)
			}
		}
	}
	return out
}

func (a *arena) fileConstant(t *graph.Test, v *graph.Value) (answer, bool) {
	if v.Origin == nil || v != producer(t) || v.Origin.Target == "" {
		return answer{}, false
	}
	d, ok := requirements(t)
	if !ok || d.subject != v {
		return answer{}, false
	}
	peers := a.domains[v.Origin.Target]
	if len(peers) == 0 || len(peers) > 128 {
		return answer{}, false
	}
	return commonAnswer(append(slices.Clone(peers), d))
}

// A scalar substitution leaves earlier, independent results intact. Extra
// slots of a multi-result call are separate bindings even without a body.
func independentSlot(arg, v *graph.Value) bool {
	return arg.Kind == "slot" && arg.Origin != nil && arg.Path == v.Path && (arg.Origin == v.Origin || arg.End <= v.Start)
}

// Project constraints onto one binding. Reject indirect uses, missing paths
// and ambiguous data flow. Independent checks keep their original answers.
func (a *arena) resultReplacement(t *graph.Test, v *graph.Value, mode string) (answer, bool) {
	if t.Incomplete || t.Skipped || v.Unknown || len(t.Checks) > 256 || (v.Type != "text" && v.Type != "number" && v.Type != "bool") {
		return answer{}, false
	}
	if !jointPath(t) {
		return answer{}, false
	}
	var projected graph.Test
	for _, c := range t.Checks {
		if len(c.Operands) == 0 {
			return answer{}, false
		}
		if graph.SameView(c.Operands[0], v) {
			if len(projected.Checks) == 0 && c.Operands[0] != v {
				return answer{}, false
			}
			copy := *c
			copy.Operands = slices.Clone(c.Operands)
			copy.Operands[0] = v
			projected.Checks = append(projected.Checks, &copy)
			continue
		}
		for _, arg := range c.Operands {
			if !independentSlot(arg, v) && a.depends(arg, v) != query.False {
				return answer{}, false
			}
		}
	}
	return replacement(&projected, v, mode)
}

// Check whether all modeled checks run together, without an optional
// branch, exception or loop that may bypass one of them.
func jointPath(t *graph.Test) bool {
	if t.Incomplete || len(t.Paths) == 0 || len(t.Checks) == 0 {
		return false
	}
	for _, p := range t.Paths {
		if p.Unknown || !p.Successful || p.CaughtFailure || len(p.Checks) != len(t.Checks) {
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
