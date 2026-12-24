package engine

import (
	"maps"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Include every static row before applying path or revision selection.
func (r *Report) compareRows(p *query.Plan, ids *identities, tests []*graph.Test, groups map[*graph.Test]*Group) {
	if !p.UsesScope("table") {
		return
	}
	rows := map[graph.Span][]*graph.Test{}
	for _, t := range tests {
		if len(t.Parameters) > 0 {
			rows[t.Span] = append(rows[t.Span], t)
		}
	}
	for _, t := range tests {
		group := groups[t]
		cases := rows[t.Span]
		if group == nil || len(cases) < 2 {
			continue
		}
		delete(rows, t.Span)
		covered := scanned(cases, groups)
		if len(cases) > 91 {
			r.cut(group, query.Cut{Limit: tablePairLimit}, covered...)
			continue
		}
		r.guarded("comparing the rows of the table", func() {
			a := newArena()
			family := a.family(cases)
			if a.sliceLimit {
				r.cut(group, query.Cut{Limit: tableSliceLimit}, covered...)
			}
			result := p.Eval("table", fields{"tables": []*node{family}}, a.fact)
			r.unanswered(group, result, covered...)
			for _, m := range result.Matches {
				owner, cases := claimOwner(m.Subject.Data, ids.tables[t.Span], cases, func(t *graph.Test) string { return ids.tests[t] })
				r.collectOwned(group, owner, cases, a, query.Result{Matches: []query.Match{m}})
			}
			if a.observationLimit {
				r.cut(group, query.Cut{Limit: observationLimit}, covered...)
			}
		}, cases...)
	}
}

// compareFamilies evaluates family rules over cases of one operation in one
// file.
func (r *Report) compareFamilies(p *query.Plan, ids *identities, families map[string][]*graph.Test, groups map[*graph.Test]*Group) {
	if !p.UsesScope("family") {
		return
	}
	for _, key := range slices.Sorted(maps.Keys(families)) {
		tests := families[key]
		if len(tests) < 2 {
			continue
		}
		i := slices.IndexFunc(tests, func(t *graph.Test) bool { return groups[t] != nil })
		if i < 0 {
			continue
		}
		g, covered := groups[tests[i]], scanned(tests, groups)
		if len(tests) > 91 {
			r.cut(g, query.Cut{Limit: familyPairLimit}, covered...)
			continue
		}
		r.guarded("comparing the tests of one function", func() {
			a := newArena()
			family := a.family(tests)
			if a.sliceLimit {
				r.cut(g, query.Cut{Limit: familySliceLimit}, covered...)
			}
			result := p.Eval("family", fields{"family": family, "families": []*node{family}}, a.fact)
			if a.observationLimit {
				r.cut(g, query.Cut{Limit: observationLimit}, covered...)
			}
			// Never attach evidence to an unrelated first member of the bucket.
			r.unanswered(g, result, covered...)
			for _, m := range result.Matches {
				anchor := g
				switch v := m.Subject.Data.(type) {
				case *casePair:
					if anchor = groups[v.a]; anchor == nil {
						anchor = groups[v.b]
					}
				case *graph.Test:
					anchor = groups[v]
				}
				if anchor == nil {
					continue
				}
				owner, cases := claimOwner(m.Subject.Data, ids.family(tests), tests, func(t *graph.Test) string { return ids.tests[t] })
				r.collectOwned(anchor, owner, cases, a, query.Result{Matches: []query.Match{m}})
			}
		}, tests...)
	}
}

// scanned names those of the tests that the scan is about. A comparison reads
// others too.
func scanned(tests []*graph.Test, groups map[*graph.Test]*Group) []string {
	var out []string
	for _, t := range tests {
		if g := groups[t]; g != nil {
			out = append(out, g.ID)
		}
	}
	return out
}
