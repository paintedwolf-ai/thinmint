package engine

import (
	"fmt"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Inclusion requires a proof over the modeled domain and a distinguishing
// result. A single accepted example cannot establish implication.
func (a *arena) strictSubset(strong, weak *node) query.Truth {
	left, ok := requirements(strong.Data.(*graph.Test))
	right, valid := requirements(weak.Data.(*graph.Test))
	if !ok || !valid || left.kind != right.kind {
		return query.Unknown
	}
	values := candidates(left, right)
	if !preserves(left, right, values) {
		return query.Unknown
	}
	for _, x := range values {
		if len(x.Raw) <= 4096 && left.replay(x) == query.False && right.replay(x) == query.True {
			a.answers[strong.ID+":"+weak.ID+"strict_subset"] = x
			return query.True
		}
	}
	if preserves(right, left, values) {
		return query.False
	}
	return query.Unknown
}
func (a *arena) relationEvidence(step query.Step) *Witness {
	if step.Op != "strict_subset" || len(step.Args) != 2 {
		return nil
	}
	key := step.Args[0] + ":" + step.Args[1] + step.Op
	x, ok := a.answers[key]
	if !ok {
		return nil
	}
	strong := a.byID[step.Args[0]].Data.(*graph.Test)
	weak := a.byID[step.Args[1]].Data.(*graph.Test)
	return &Witness{Type: x.Kind, Value: x.Raw, Validated: true, ValidatedValue: x.Raw, Assumptions: clip(fmt.Sprintf("Accepted by %s at %s:%d and rejected by %s at %s:%d. Every modeled answer admitted by the latter passes the former.", weak.Name, weak.Path, weak.Line, strong.Name, strong.Path, strong.Line))}
}

// Match row values by binding identity and argument position. Different
// labels, unused columns and similar-looking literals are insufficient.
func varyingInput(a, b *graph.Test) query.Truth {
	if a.Span != b.Span || len(a.Parameters) == 0 || len(a.Parameters) != len(b.Parameters) {
		return query.False
	}
	x, y := producer(a), producer(b)
	if x == nil || y == nil || x.Origin == nil || y.Origin == nil || len(x.Origin.Arguments) != len(y.Origin.Arguments) {
		return query.Unknown
	}
	varied := false
	for i, arg := range x.Origin.Arguments {
		other := y.Origin.Arguments[i]
		l, ok := literal(arg)
		r, valid := literal(other)
		if !ok || !valid {
			return query.Unknown
		}
		if l == r {
			continue
		}
		bound := false
		for j, param := range a.Parameters {
			if param == arg && b.Parameters[j] == other {
				bound = true
				break
			}
		}
		if !bound {
			return query.False
		}
		varied = true
	}
	return truth(varied)
}

func (a *arena) weakerCase(m query.Match) *graph.Test {
	for _, step := range m.Proof {
		if step.Op == "strict_subset" && step.Truth == query.True && len(step.Args) == 2 {
			return a.byID[step.Args[1]].Data.(*graph.Test)
		}
	}
	return nil
}

// Include every static row before applying path or revision selection.
func (r *Report) compareRows(p *query.Plan, ids *identities, tests []*graph.Test, groups map[*graph.Test]*Group) {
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
		if len(cases) > 91 {
			r.cut(group, "table exceeds pair limit")
			continue
		}
		a := newArena()
		family := a.family(cases)
		if a.sliceLimit {
			r.cut(group, "table slice limit")
		}
		result := p.Eval("table", fields{"tables": []*node{family}}, a.fact)
		matches := result.Matches
		result.Matches = nil
		r.collect(group, a, result)
		for _, m := range matches {
			owner, covered := claimOwner(m.Subject.Data, ids.tables[t.Span], cases, a.weakerCase(m), func(t *graph.Test) string { return ids.tests[t] })
			r.collectOwned(group, owner, covered, a, query.Result{Matches: []query.Match{m}}, nil)
		}
		if a.observationLimit {
			r.cut(group, "observation limit")
		}
	}
}
