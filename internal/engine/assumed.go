package engine

import (
	"cmp"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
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
// the source: the calls that its path, and each path that its proof rests on,
// has to pass, and what the reading of its tests takes for granted. A claim about
// several declarations names them as cases. Any other claim is about the tests
// of the arena.
func (a *arena) assumed(data any, proof []query.Step, cases []*graph.Test) []graph.Assumption {
	var out []graph.Assumption
	if p, ok := data.(*graph.Path); ok {
		out = passed(p)
	}
	for _, step := range proof {
		for _, id := range step.Args {
			if n := a.byID[id]; n != nil {
				if p, ok := n.Data.(*graph.Path); ok {
					out = append(out, passed(p)...)
				}
			}
		}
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
		return cmp.Or(cmp.Compare(a.Span.Path, b.Span.Path), cmp.Compare(a.Span.Line, b.Span.Line), cmp.Compare(a.Reason, b.Reason), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Span.Start, b.Span.Start))
	})
	return slices.CompactFunc(out, func(a, b graph.Assumption) bool {
		return a.Span.Path == b.Span.Path && a.Span.Line == b.Span.Line && a.Reason == b.Reason && a.Name == b.Name
	})
}
