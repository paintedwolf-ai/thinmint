package engine

import (
	"cmp"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// callReturns is what a path relies on for each call whose end is not known.
const callReturns = "the call returns"

// passed lists the calls that a path passes without knowing that they return.
func passed(p *graph.Path) []graph.Assumption {
	var out []graph.Assumption
	for _, op := range p.Assumptions {
		out = append(out, graph.Assumption{Reason: callReturns, Name: clip(canonicalBinding(op.Name)), Span: op.Span})
	}
	return out
}

// assumed is everything that a finding about data relies on without evidence in
// the source: what its evidence states and what the reading of its tests takes
// for granted. A claim about several declarations names them as cases. Any other
// claim is about the tests of the arena.
func (a *arena) assumed(data any, cases []*graph.Test) []graph.Assumption {
	var out []graph.Assumption
	if p, ok := data.(*graph.Path); ok {
		out = passed(p)
	}
	if len(cases) == 0 {
		for x := range a.nodes {
			if t, ok := x.(*graph.Test); ok && t != nil {
				cases = append(cases, t)
			}
		}
	}
	for _, t := range cases {
		out = append(out, t.Assumed...)
	}
	slices.SortFunc(out, func(a, b graph.Assumption) int {
		return cmp.Or(cmp.Compare(a.Span.Path, b.Span.Path), cmp.Compare(a.Span.Start, b.Span.Start), cmp.Compare(a.Reason, b.Reason), cmp.Compare(a.Name, b.Name))
	})
	return slices.Compact(out)
}
