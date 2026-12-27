package engine

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func completeTurns(p *graph.Path) bool {
	return !p.Unknown && !p.GuardIncomplete && !p.Merged && !p.MayCatch && len(p.Doubted) == 0
}

func branchSide(v *graph.Value, taken bool) (*graph.Value, bool) {
	for v != nil && !v.Unknown && v.Kind == "expression" && v.Name == "!" && len(v.Args) == 1 {
		v, taken = v.Args[0], !taken
	}
	return v, taken
}

// Replay the value fixed by either side against the other. A projection
// such as the message of an error is distinct from the error itself.
func guardConflict(c *graph.Check, p *graph.Path) query.Truth {
	guard, taken := branchSide(p.Guard, p.TookThen)
	input, _, constant := branchValues(guard)
	if input == nil || c.Kind == "condition" || !completeTurns(p) {
		return query.Unknown
	}
	if !slices.Contains(c.Operands, input) {
		return query.False
	}
	if guard != input && constant == nil {
		if len(c.Operands) != 2 || (c.Kind != "equal" && c.Kind != "not_equal") {
			return query.Unknown
		}
		for _, x := range c.Operands {
			if x != nil && !x.Unknown && x.Kind == "null" {
				return truth((c.Kind == "equal") != ((guard.Name == "==") == taken))
			}
		}
		return query.Unknown
	}
	derive := lower
	if guard.Name == "===" || guard.Name == "!==" {
		derive = scalarConstraint
	}
	subject, check, ok := derive(c)
	if !ok || subject != input {
		return query.Unknown
	}
	if guard == input {
		switch check.op {
		case "equal":
			return truth(check.want.empty() == taken)
		case "truthy", "falsy":
			return truth((check.op == "truthy") != taken)
		}
		return query.Unknown
	}
	forced, _ := scalarInput(constant)
	accepts := check.eval(forced)
	if accepts == query.Unknown {
		return query.Unknown
	}
	// Equality fixes the checked value. On the opposite branch the
	// literal bypasses the check, so replay that exact counterexample.
	if (guard.Name == "==" || guard.Name == "===") == taken {
		return truth(accepts == query.False)
	}
	if accepts == query.False {
		return query.False
	}
	if check.op == "equal" {
		return query.True
	}
	return query.Unknown
}
