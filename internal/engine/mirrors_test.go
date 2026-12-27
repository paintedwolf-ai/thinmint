package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestMirroredArithmeticDomains(t *testing.T) {
	n, i := number(2).value(), number(3).value()
	n.NumberKind, i.NumberKind = graph.DefaultNumber, graph.IntegerNumber
	expr := func(op string, a, b *graph.Value) *graph.Value {
		return &graph.Value{Kind: "expression", Name: op, Args: []*graph.Value{a, b}}
	}
	for _, tc := range []struct {
		name string
		v    *graph.Value
		want query.Truth
	}{
		{"separate comparisons", expr("==", expr("==", i, i), expr("==", n, n)), query.True},
		{"mixed arithmetic", expr("-", expr("*", i, i), n), query.Unknown},
		{"unmodeled equality", expr("===", n, n), query.Unknown},
	} {
		op := &graph.Operation{Pure: true, Total: true, Returned: tc.v}
		if got := returnedExpression(op, tc.v); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}
