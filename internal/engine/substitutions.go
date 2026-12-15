package engine

import (
	"fmt"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Replay a single strategy across the entire bucket. An argument strategy
// must use the same formal position in every invocation.
func familyReplacement(tests []*graph.Test, mode string) (answer, bool) {
	if len(tests) < 2 || len(tests) > 91 {
		return answer{}, false
	}
	ds := make([]domain, 0, len(tests))
	var first *graph.Operation
	for _, t := range tests {
		d, ok := requirements(t)
		if !ok || d.subject != producer(t) || !isolated(t) {
			return answer{}, false
		}
		op := d.subject.Origin
		if !op.Production {
			return answer{}, false
		}
		if first == nil {
			first = op
		}
		if op.Target != first.Target || len(op.Arguments) != len(first.Arguments) {
			return answer{}, false
		}
		ds = append(ds, d)
	}
	switch mode {
	case "constant":
		return commonAnswer(ds)
	case "argument":
		for i := range first.Arguments {
			valid := true
			for _, d := range ds {
				x, ok := literal(d.subject.Origin.Arguments[i])
				if !ok || d.replay(x) != query.True {
					valid = false
					break
				}
			}
			if valid {
				return answer{"argument", fmt.Sprintf("return argument %d", i+1)}, true
			}
		}
	case "success", "empty":
		x, ok := replacement(tests[0], ds[0].subject, mode)
		if !ok {
			return answer{}, false
		}
		for _, d := range ds[1:] {
			if (mode == "success" && !d.booleanResult()) || d.replay(x) != query.True {
				return answer{}, false
			}
		}
		return x, true
	}
	return answer{}, false
}

func omitWrite(t *graph.Test, op *graph.Operation) (answer, bool) {
	if !jointPath(t) || op.Unknown || len(op.Effects) != 1 || len(op.Results) != 1 || len(t.Operations) != 1 {
		return answer{}, false
	}
	effect := op.Effects[0]
	if effect.Kind != "write" || effect.Escapes || effect.Subject == nil || op.Summary == nil || !op.Summary.Complete {
		return answer{}, false
	}
	x, ok := literal(op.Returned)
	if !ok {
		return answer{}, false
	}
	d, ok := requirements(t)
	if !ok || d.subject != op.Results[0] || d.replay(x) != query.True {
		return answer{}, false
	}
	return answer{"omitted write", fmt.Sprintf("omit write at line %d and return %s %q", effect.Line, x.Kind, x.Raw)}, true
}

// A local comparison of two missing lookups survives unless a separate
// assertion reads either binding. Do not infer a runtime path to absence.
func (a *arena) bothMissing(t *graph.Test, c *graph.Check) bool {
	if c.Kind != "equal" || len(c.Operands) != 2 || c.Operands[0] == c.Operands[1] || len(c.Controls) > 0 {
		return false
	}
	for _, operand := range c.Operands {
		if !graph.NullableLookup(operand) {
			return false
		}
		for _, other := range t.Checks {
			if other == c {
				continue
			}
			if other.Kind == "condition" {
				return false
			}
			for _, arg := range other.Operands {
				// A separate observation of the same lookup may already
				// require a real object, even across repeated evaluations.
				if graph.NullableLookup(arg) && arg.Name == operand.Name {
					x, _ := arg.Args[0].StringValue()
					y, _ := operand.Args[0].StringValue()
					if x == y {
						return false
					}
				}
				if a.depends(arg, operand) != query.False {
					return false
				}
			}
			for _, arg := range other.Controls {
				if a.depends(arg, operand) != query.False {
					return false
				}
			}
		}
	}
	return true
}
