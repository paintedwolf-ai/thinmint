package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A check that fails when x <= 1 holds must not be read as x <= 1.
func TestNegatedComparison(t *testing.T) {
	x := &graph.Value{Kind: "call"}
	one := &graph.Value{Kind: "number", Raw: "1"}
	for _, tc := range []struct {
		variant    string
		constrains bool
		gt, le     query.Truth
	}{
		{"", true, query.False, query.True},
		{"negated", false, query.Unknown, query.False},
	} {
		c := &graph.Check{Kind: "le", Variant: tc.variant, Operands: []*graph.Value{x, one}}
		if _, _, ok := lower(c); ok != tc.constrains {
			t.Errorf("%q: constrains %v, want %v", tc.variant, ok, tc.constrains)
		}
		a := newArena()
		n := a.wrap(c)
		for op, want := range map[string]query.Truth{"gt": tc.gt, "le": tc.le, "equal": query.False} {
			if got := a.fact("check_operator", []any{n, op}); got != want {
				t.Errorf("%q: %s is %v, want %v", tc.variant, op, got, want)
			}
		}
	}
	a := newArena()
	never := a.wrap(&graph.Check{Kind: "interaction", Variant: "negated", Operands: []*graph.Value{x}})
	if got := a.fact("check_operator", []any{never, "interaction"}); got != query.True {
		t.Errorf("a call that must not happen is %v as an interaction", got)
	}
}
