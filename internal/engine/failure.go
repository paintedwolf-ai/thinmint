package engine

import (
	"github.com/paintedwolf-ai/thin/internal/graph"
	"github.com/paintedwolf-ai/thin/internal/query"
)

// Inlined helpers report their own assertion location. The producing
// call is still in the caller, so compare invocation spans.
func earlierSuccess(c *graph.Check, v *graph.Value) bool {
	if len(c.Operands) != 2 || c.Kind != "equal" || c.Operands[1].Kind != "null" {
		return false
	}
	previous := c.Operands[0].Origin
	return previous != nil && previous != v.Origin && previous.Path == v.Path && previous.End <= v.Start
}

// All outcomes must be observed directly and independently. Preserve any
// preceding successful setup checks. Reject an alternative that could
// influence another checked invocation.
func outcomeReplacement(t *graph.Test, v *graph.Value, mode string) (answer, bool) {
	if t.Skipped || len(t.Checks) > 64 || !jointPath(t) {
		return answer{}, false
	}
	var found answer
	var a arena
	started := false
	for _, c := range t.Checks {
		if !started && earlierSuccess(c, v) {
			// A positive control for the same operation is evidence of a
			// discrimination contract, even without a particular failure type.
			previous := c.Operands[0].Origin
			if v.Origin != nil && (previous.Target != "" && previous.Target == v.Origin.Target ||
				previous.Target == "" && v.Origin.Target == "" && previous.Name != "" && previous.Name == v.Origin.Name) {
				return answer{}, false
			}
			continue
		}
		observed, ok := graph.ObservedOutcome(c, t.Lang)
		if !ok || observed.Failure != (mode == "wrong_failure") {
			return answer{}, false
		}
		started = true
		if c.Operands[0] != v {
			if a.depends(c.Operands[0], v) != query.False {
				return answer{}, false
			}
			continue
		}
		proposal := answer{observed.Kind, observed.Alternative}
		if found.Kind != "" && found != proposal {
			return answer{}, false
		}
		found = proposal
	}
	return found, found.Kind != ""
}
