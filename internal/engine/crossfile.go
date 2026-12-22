package engine

import (
	"maps"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Delay filtering until cross-file comparisons have contributed their findings.
type pendingCase struct {
	part  *Report
	test  *graph.Test
	group *Group
	index int
}

func (r *Report) deferCase(t *graph.Test, g *Group, o Options) pendingCase {
	copy := *t
	copy.Values = nil
	copy.Dependencies = nil
	ix := len(r.Diagnostics)
	if o.Diagnostics {
		r.Diagnostics = append(r.Diagnostics, Diagnostic{})
	}
	return pendingCase{r, &copy, g, ix}
}

func (r *Report) finishFamilies(p *query.Plan, o Options, pending [][]pendingCase) {
	families := map[string][]*graph.Test{}
	groups := map[*graph.Test]*Group{}
	for _, file := range pending {
		for _, c := range file {
			t := c.test
			op := producer(t).Origin
			key := []string{t.Lang, op.Target}
			for _, arg := range op.Arguments {
				x, _ := literal(arg)
				key = append(key, x.Kind, x.Raw)
			}
			k := digest(key...)
			families[k] = append(families[k], t)
			groups[t] = c.group
		}
	}
	for k, tests := range families {
		if tests[0].Path == tests[len(tests)-1].Path {
			delete(families, k)
		}
	}
	r.compareFamilies(p, nil, families, groups, true, "")
	for _, file := range pending {
		for _, c := range file {
			c.part.include(c.group, o)
			if o.Diagnostics {
				c.part.Diagnostics[c.index] = diagnostic(c.group, c.test)
			}
		}
	}
}

// Full scans also compare identical inputs across files. The second pass
// consumes cross-file pairs only. Family-wide witnesses remain file-local.
func (r *Report) compareFamilies(p *query.Plan, fileTests []*graph.Test, families map[string][]*graph.Test, groups map[*graph.Test]*Group, across bool, pathOverride string) {
	canonicalIDFor := func(t *graph.Test, fallback string) string {
		if t == nil {
			return fallback
		}
		if len(fileTests) > 0 {
			return groupIDForTestInFile(fileTests, t, pathOverride)
		}
		if g := groups[t]; g != nil {
			return g.ID
		}
		return fallback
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
		g := groups[tests[i]]
		if len(tests) > 91 {
			r.cut(g, "family exceeds pair limit")
			continue
		}
		a := newArena()
		family := a.family(tests)
		if across {
			pairs := family.Fields["pairs"].([]*node)
			family.Fields["pairs"] = slices.DeleteFunc(pairs, func(n *node) bool {
				v := n.Data.(*casePair)
				return v.a.Path == v.b.Path
			})
		}
		if a.sliceLimit {
			r.cut(g, "family slice limit")
		}
		roots := fields{"family": family, "families": []*node{family}}
		if across {
			roots["families"] = []*node{}
		}
		result := p.Eval("family", roots, a.fact)
		if a.observationLimit {
			r.cut(g, "observation limit")
		}
		// Never attach evidence to an unrelated first member of the bucket.
		matches := result.Matches
		result.Matches = nil
		r.collect(g, a, result)
		for i, m := range matches {
			if m.Subject == nil {
				continue
			}
			var related []graph.Span
			anchor := g
			canonical := tests[0]
			if pair, ok := m.Subject.Data.(*casePair); ok {
				canonical = pair.a
				anchor = groups[pair.a]
				if weak := a.weakerCase(m); weak != nil {
					canonical = weak
					if groups[weak] != nil {
						anchor = groups[weak]
					}
				}
				if anchor == nil {
					anchor = groups[pair.b]
				}
				if anchor == nil {
					continue
				}
				related = foldDuplicates(m, pair, matches[i+1:], groups)
			} else if across {
				continue
			} else if member, ok := m.Subject.Data.(*graph.Test); ok {
				canonical = member
				anchor = groups[member]
				if anchor == nil {
					continue
				}
			}
			idGroup := canonicalIDFor(canonical, anchor.ID)
			r.collectRelatedWithGroupID(anchor, idGroup, a, query.Result{Matches: []query.Match{m}}, related)
		}
	}
}
