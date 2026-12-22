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
