package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestAsksForOnePolarity(t *testing.T) {
	for _, c := range []struct {
		name     string
		kind     string
		op       string
		wantIncp bool
	}{
		{"truthy disjunction ||", "truthy", "||", true},
		{"truthy disjunction or", "truthy", "or", true},
		{"truthy conjunction &&", "truthy", "&&", false},
		{"truthy conjunction and", "truthy", "and", false},
		{"falsy conjunction &&", "falsy", "&&", true},
		{"falsy conjunction and", "falsy", "and", true},
		{"falsy disjunction ||", "falsy", "||", false},
		{"falsy disjunction or", "falsy", "or", false},
		{"equality check on ||", "equal", "||", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			expr := &graph.Value{Kind: "expression", Name: c.op}
			chk := &graph.Check{Kind: c.kind, Operands: []*graph.Value{expr}}
			test := &graph.Test{Name: "t", Checks: []*graph.Check{chk}, Values: []*graph.Value{expr}}
			a := newArena()
			n := a.wrap(test)
			if got := n.Incomplete["subjects"]; got != c.wantIncp {
				t.Errorf("Incomplete[subjects] = %v, want %v", got, c.wantIncp)
			}
		})
	}
}
