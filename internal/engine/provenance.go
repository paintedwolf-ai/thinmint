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

// A unique integer satisfying several bounds is already pinned down.
func alternativesWitness(t *graph.Test, v *graph.Value) (answer, answer, query.Truth) {
	d, ok := requirements(t)
	if !ok || d.subject != v {
		return answer{}, answer{}, query.Unknown
	}
	var first answer
	for _, x := range candidates(d) {
		if d.replay(x) != query.True {
			continue
		}
		if first.Kind == "" {
			first = x
		} else if x != first {
			return first, x, query.True
		}
	}
	return answer{}, answer{}, query.Unknown
}

type fileDomain struct {
	checks []domain
	open   bool
}

// A constant must also work when the result is the other operand.
// Only a mandatory check on the result itself supplies a replayable domain.
func fileDomains(tests []*graph.Test) map[string]fileDomain {
	out := map[string]fileDomain{}
	for _, t := range tests {
		if t.Skipped {
			continue
		}
		for _, c := range t.Checks {
			d, ok := requirements(&graph.Test{Checks: []*graph.Check{c}})
			for _, v := range c.Operands {
				if v == nil || v.Origin == nil || !v.Origin.Production || v.Origin.Target == "" {
					continue
				}
				id := v.Origin.Target
				peers := out[id]
				if peers.open {
					continue
				}
				if !ok || d.subject != v || len(peers.checks) >= 128 || !mandatoryCheck(t, c) {
					peers.open = true
				} else {
					peers.checks = append(peers.checks, d)
				}
				out[id] = peers
			}
		}
	}
	return out
}

func mandatoryCheck(t *graph.Test, c *graph.Check) bool {
	paths := modeledPaths(t)
	return len(paths) > 0 && !slices.ContainsFunc(paths, func(p *graph.Path) bool {
		return p.Unknown || p.HasCaughtFailure() || !slices.Contains(p.Checks, c)
	})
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
	if peers.open || len(peers.checks) == 0 {
		return answer{}, false
	}
	return commonAnswer(append(slices.Clone(peers.checks), d))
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
