package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestUnmarkedNumbersDoNotProveInputIdentity(t *testing.T) {
	unmarked := number(2).value()
	for _, category := range []graph.NumberKind{graph.IntegerNumber, graph.DefaultNumber, graph.UnknownNumber, graph.RealNumber, graph.CharacterNumber} {
		other := number(2).value()
		other.NumberKind = category
		if sameLiteral(unmarked, other, true) != query.Unknown || sameLiteral(other, unmarked, true) != query.Unknown {
			t.Errorf("unmarked comparison settled with %+v", category)
		}
		if sameSubject(unmarked, other, revisionWrites{}) {
			t.Errorf("unmarked input matched across revisions with %+v", category)
		}
	}
}

func TestNumericAgreementNeedsComparisonSemantics(t *testing.T) {
	x, y := number(2).value(), number(2).value()
	x.NumberKind = graph.IntegerNumber
	c := &graph.Check{Kind: "equal", Operands: []*graph.Value{x, y}}
	for _, operands := range [][]*graph.Value{{x, y}, {y, x}} {
		c.Operands = operands
		for _, kind := range []graph.NumberKind{graph.RealNumber, graph.DefaultNumber} {
			y.NumberKind = kind
			c.SameType = true
			if matchingLiterals(c) != query.False {
				t.Errorf("strict comparison matched categories %v and %v", x.NumberKind, kind)
			}
			c.SameType = false
			want := query.Unknown
			if kind == graph.RealNumber {
				want = query.True
			}
			if got := matchingLiterals(c); got != want {
				t.Errorf("ordinary comparison with %v: got %v, want %v", kind, got, want)
			}
		}
	}
}
