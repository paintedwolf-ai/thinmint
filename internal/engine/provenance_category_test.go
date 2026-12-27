package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestUnmarkedNumbersDoNotProveInputIdentity(t *testing.T) {
	unmarked := number(2).value()
	for _, category := range []graph.ValueSemantics{{IntegerLiteral: true}, {DefaultNumber: true}, {}} {
		other := number(2).value()
		other.ValueSemantics = category
		if sameLiteral(unmarked, other) != query.Unknown || sameLiteral(other, unmarked) != query.Unknown {
			t.Errorf("unmarked comparison settled with %+v", category)
		}
		if sameSubject(unmarked, other, revisionWrites{}) {
			t.Errorf("unmarked input matched across revisions with %+v", category)
		}
	}
}
