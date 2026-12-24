package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A result guard asks about one target for each unknown. Growing that set
// must not multiply the number of walks through the target's dependencies.
func TestResultReachWork(t *testing.T) {
	source := &graph.Value{Kind: "call"}
	target := source
	for range 128 {
		target = &graph.Value{Kind: "call", Deps: []*graph.Value{target}}
	}
	allocations := func(n int) float64 {
		a := newArena()
		unknowns := make([]*graph.Unknown, n)
		for i := range unknowns {
			input := &graph.Value{Kind: "call"}
			if i == n-1 {
				input = source
			}
			unknowns[i] = &graph.Unknown{Extent: graph.CallExtent, Reach: []*graph.Value{input}}
		}
		graph.Settle(unknowns)
		members, result := many(a, unknowns), a.wrap(target)
		return testing.AllocsPerRun(5, func() {
			var batch arena
			for i, u := range members {
				got := batch.fact("unknown_reaches", []any{u, result})
				if got != truth(i == n-1) {
					t.Fatalf("member %d of %d: %v", i, n, got)
				}
			}
		})
	}
	small, large := allocations(8), allocations(128)
	if large > small*3 {
		t.Fatalf("reach allocations grew from %.0f to %.0f for one target", small, large)
	}
}
