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
		x, accepted := replacementTruth(tests[0], ds[0].subject, mode)
		if accepted != query.True {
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
