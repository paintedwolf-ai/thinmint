package engine

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Compare ordered operators after binding the callee's parameters. Evaluating
// to the same answer at one input is insufficient to establish this relation.
func returnedExpression(op *graph.Operation, expected *graph.Value) query.Truth {
	if op.Unknown || !op.Pure || !op.Total || op.Returned == nil || expected.Unknown {
		return query.Unknown
	}
	if op.Returned.Kind != "expression" || expected.Kind != "expression" {
		return query.False
	}
	remaining := 256
	var compare func(x, y *graph.Value, depth int) query.Truth
	compare = func(x, y *graph.Value, depth int) query.Truth {
		remaining--
		if remaining < 0 || depth > 16 || x.Unknown || y.Unknown {
			return query.Unknown
		}
		if x.Kind != "expression" || y.Kind != "expression" {
			a, ok := literal(x)
			b, valid := literal(y)
			if !ok || !valid {
				return query.Unknown
			}
			return truth(a == b)
		}
		if x.Name != y.Name || len(x.Args) != len(y.Args) {
			return query.False
		}
		switch x.Name {
		case "+", "-", "*", "==", "!=":
		default:
			return query.Unknown
		}
		if len(x.Args) == 0 || len(x.Args) > 2 {
			return query.Unknown
		}
		for i, arg := range x.Args {
			if t := compare(arg, y.Args[i], depth+1); t != query.True {
				return t
			}
		}
		return query.True
	}
	return compare(op.Returned, expected, 0)
}

// unconfigured reports whether no test code states what the call returns.
func unconfigured(op *graph.Operation) query.Truth {
	return truth(op.Configuration == nil)
}

// effectFree reports whether the call changes nothing that a test can see.
// Operation.Effects is only populated as far as the callee shows what it changes,
// so an empty slice on a non-pure call stays unknown.
func effectFree(op *graph.Operation) query.Truth {
	if op.Pure {
		return truth(len(op.Effects) == 0)
	}
	if len(op.Effects) > 0 {
		return query.False
	}
	return query.Unknown
}

// effectsOpen reports whether a call may change more than its effects say.
func effectsOpen(op *graph.Operation) bool {
	return !op.Pure && (len(op.Effects) == 0 && effectFree(op) != query.True || op.Summary != nil && !op.Summary.Complete)
}

// Match the bound response only. Invocation arguments are also dependencies
// of the call and cannot establish what the stub returns.
func configuredValue(op *graph.Operation, expected *graph.Value) query.Truth {
	if op.AsyncResponse {
		return query.False
	}
	if op.Unknown || op.Configuration == nil {
		return query.Unknown
	}
	config := op.Configuration
	if config.Unknown || len(config.Arguments) != 1 {
		return query.Unknown
	}
	a, ok := literal(config.Arguments[0])
	b, valid := literal(expected)
	if !ok || !valid {
		return query.Unknown
	}
	return truth(a == b)
}
