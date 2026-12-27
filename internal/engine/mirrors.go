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
	var compare func(x, y *graph.Value, depth int) (graph.NumberKind, query.Truth)
	compare = func(x, y *graph.Value, depth int) (graph.NumberKind, query.Truth) {
		remaining--
		if remaining < 0 || depth > 16 || x.Unknown || y.Unknown {
			return graph.UnknownNumber, query.Unknown
		}
		if x.Kind != "expression" || y.Kind != "expression" {
			return x.NumberKind, sameLiteral(x, y, true)
		}
		if x.Name != y.Name || len(x.Args) != len(y.Args) {
			return graph.UnknownNumber, query.False
		}
		arithmetic := x.Name == "+" || x.Name == "-" || x.Name == "*"
		if len(x.Args) != 2 || !arithmetic && x.Name != "==" && x.Name != "!=" {
			return graph.UnknownNumber, query.Unknown
		}
		var kinds [2]graph.NumberKind
		for i, arg := range x.Args {
			kind, same := compare(arg, y.Args[i], depth+1)
			if same != query.True {
				return graph.UnknownNumber, same
			}
			kinds[i] = kind
		}
		if arithmetic {
			// Repeating an incompatible operation need not produce a value.
			a, b := kinds[0], kinds[1]
			if a == graph.DefaultNumber && b == graph.IntegerNumber || b == graph.DefaultNumber && a == graph.IntegerNumber {
				return graph.UnknownNumber, query.Unknown
			}
			if a == b {
				return a, query.True
			}
		}
		return graph.UnknownNumber, query.True
	}
	_, same := compare(op.Returned, expected, 0)
	return same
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
