package engine

import (
	"fmt"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// Summarize resolved direct calls before revision filtering. Never retain
// file graphs or join operations by spelling across declaration boundaries.
type companion struct {
	target        string
	site          graph.Span
	accepted      answer
	exact, closed bool
}

func companionCalls(t *graph.Test) []companion {
	if t.Skipped {
		return nil
	}
	var out []companion
	for _, op := range t.Operations {
		if op.Target == "" || !op.Production {
			continue
		}
		one := companion{target: op.Target, site: op.Span}
		if len(t.Checks) <= 64 && len(op.Results) == 1 && len(t.Operations) <= 128 {
			v := op.Results[0]
			if !v.Unknown && !v.Killed && !v.Mutated && t.Supports(v) {
				for _, c := range t.Checks {
					if subject, p, ok := lower(c); ok && subject == v && p.op == "equal" && len(c.Controls) == 0 {
						one.accepted = p.want
						one.exact = true
						one.site = c.Operands[1].Span
						if c.Operands[1] == v {
							one.site = c.Operands[0].Span
						}
						break
					}
					if subject, candidate := iterationAnswer(c, nil); subject == v {
						one.accepted = candidate
					}
				}
			}
		}
		// A direct exact comparison can refute a proposed answer on its own.
		// Acceptance requires accounting for every check.
		one.closed = len(t.Checks) == 1 && one.accepted.Kind != ""
		out = append(out, one)
	}
	return out
}

func (r *Report) compareIterationEvidence(files [][]companion) {
	byTarget := map[string][]companion{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.iterationTarget != "" {
				byTarget[f.iterationTarget] = nil
			}
		}
	}
	for _, file := range files {
		for _, c := range file {
			if calls, ok := byTarget[c.target]; ok && len(calls) <= 256 {
				byTarget[c.target] = append(byTarget[c.target], c)
			}
		}
	}
	for _, g := range r.Groups {
		for i := range g.Findings {
			f := &g.Findings[i]
			calls := byTarget[f.iterationTarget]
			if len(calls) < 2 || len(calls) > 256 {
				continue
			}
			var exact *companion
			same := true
			var other graph.Span
			for j := range calls {
				c := &calls[j]
				if !c.closed || c.accepted != (answer{f.Witness.Type, f.Witness.Value}) {
					same = false
				}
				if c.site.Path != g.Declaration.Path || c.site.Start < g.Declaration.Start || c.site.End > g.Declaration.End {
					other = c.site
				}
				if !c.exact {
					continue
				}
				if exact != nil && exact.accepted.Kind == c.accepted.Kind && exact.accepted != c.accepted {
					f.Witness.Assumptions += " Separate checks require distinct answers. A constant cannot satisfy those mappings."
					f.addSite(exact.site)
					f.addSite(c.site)
					break
				}
				exact = c
			}
			if same && other.Path != "" {
				f.Witness.Assumptions += fmt.Sprintf(" The same answer passes the modeled assertions on all %d resolved direct calls in the selected tests. Unresolved and indirect calls are outside this comparison.", len(calls))
				f.addSite(other)
				f.ReplayScope = "resolved-calls"
			}
		}
	}
}
