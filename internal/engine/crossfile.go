package engine

import (
	"maps"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/evaluation"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Reserve the original inventory position. Include the group exactly once,
// after all findings are known, so filtering and diagnostics see the same set.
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
	ix := len(r.Inventory)
	r.Inventory = append(r.Inventory, evaluation.Unit{})
	if o.Diagnostics {
		r.Diagnostics = append(r.Diagnostics, Diagnostic{})
	}
	return pendingCase{r, &copy, g, ix}
}
func (c pendingCase) finish(current *snapshot, o Options) {
	part := c.part
	i := len(part.Inventory)
	part.include(c.group, c.test, current.files[c.test.Path], o)
	part.Inventory[c.index] = part.Inventory[i]
	part.Inventory = part.Inventory[:i]
	if o.Diagnostics {
		part.Diagnostics[c.index] = part.Diagnostics[i]
		part.Diagnostics = part.Diagnostics[:i]
	}
}
func (r *Report) finishFamilies(p *query.Plan, o Options, current *snapshot, pending [][]pendingCase) {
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
	r.compareFamilies(p, families, groups, true)
	for _, file := range pending {
		for _, c := range file {
			c.finish(current, o)
		}
	}
}

// Full scans also compare identical inputs across files. The second pass
// consumes cross-file pairs only. Family-wide witnesses remain file-local.
func (r *Report) compareFamilies(p *query.Plan, families map[string][]*graph.Test, groups map[*graph.Test]*Group, across bool) {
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
			if pair, ok := m.Subject.Data.(*casePair); ok {
				anchor = groups[pair.a]
				if weak := a.weakerCase(m); weak != nil && groups[weak] != nil {
					anchor = groups[weak]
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
				anchor = groups[member]
				if anchor == nil {
					continue
				}
			}
			r.collectRelated(anchor, a, query.Result{Matches: []query.Match{m}}, related)
		}
	}
}
