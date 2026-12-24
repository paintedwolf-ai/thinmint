package engine

import (
	"fmt"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// revisionFile is one file at one revision, ready for rule evaluation.
type revisionFile struct {
	snapshot *snapshot
	tests    []*graph.Test
	families map[string][]*graph.Test
	rows     map[graph.Span][]*graph.Test
	groups   map[*graph.Test]*Group
	report   *Report // of this revision
}

func fileAt(r *Report, s *snapshot, tests []*graph.Test, groups map[*graph.Test]*Group) *revisionFile {
	f := &revisionFile{report: r, snapshot: s, tests: tests, families: map[string][]*graph.Test{}, rows: map[graph.Span][]*graph.Test{}, groups: groups}
	for _, t := range tests {
		if key := bucket(t); key != "" {
			f.families[key] = append(f.families[key], t)
		}
		if len(t.Parameters) > 0 {
			f.rows[t.Span] = append(f.rows[t.Span], t)
		}
	}
	return f
}

// related returns the declarations a rule of this scope compares t with.
func (f *revisionFile) related(scope string, t *graph.Test) []*graph.Test {
	if scope == "table" {
		return f.rows[t.Span]
	}
	return f.families[bucket(t)]
}

func (f *revisionFile) arena() *arena {
	a := newArena()
	a.fileTests = f.tests
	return a
}

// roots lists what a rule of this scope evaluates for t.
func (f *revisionFile) roots(a *arena, scope string, t *graph.Test) []fields {
	switch scope {
	case "test":
		return []fields{{"test": a.wrap(t)}}
	case "table":
		return []fields{{"tables": []*node{a.family(f.related(scope, t))}}}
	}
	family := a.family(f.related(scope, t))
	return []fields{{"family": family, "families": []*node{family}}}
}

// absence checks whether an unmatched claim about t could have been missed.
// The same callback decides whether an unknown candidate is that claim.
func (f *revisionFile) absence(p *query.Plan, rule query.Rule, t *graph.Test, same func(any) bool) baseState {
	if f.report.failed[t] {
		return undecided
	}
	state := undecided
	f.report.guarded("comparing the revisions", func() { state = f.checkAbsence(p, rule, t, same) }, t)
	return state
}

func (f *revisionFile) checkAbsence(p *query.Plan, rule query.Rule, t *graph.Test, same func(any) bool) baseState {
	if (rule.Scope == "family" || rule.Scope == "table") && len(f.related(rule.Scope, t)) > 91 {
		return undecided
	}
	a := f.arena()
	for _, roots := range f.roots(a, rule.Scope, t) {
		result, err := p.EvalRule(rule.ID, rule.Scope, roots, a.fact)
		if slices.ContainsFunc(result.Cuts, func(c query.Cut) bool { return c.Limit.OmitsAnswers() }) {
			return capped
		}
		if err != nil || a.observationLimit || a.sliceLimit || a.limited {
			return undecided
		}
		if result.Unknown == 0 {
			continue
		}
		trace, err := p.TraceRule(rule.ID, rule.Scope, roots, a.fact)
		if err != nil || trace.Incomplete || trace.BudgetExhausted || trace.BindingsTruncated {
			return undecided
		}
		for _, b := range trace.Bindings {
			if b.Truth == query.Unknown && same(b.Subject.Data) {
				return undecided
			}
		}
	}
	return absent
}

// comparison pairs one file's current declarations with the base revision.
type comparison struct {
	plan         *query.Plan
	now, was     *revisionFile
	prior, later map[*graph.Test]*graph.Test
	present      map[string]bool
	wholeClaims  map[string][]*graph.Test
}

func isPair(cases []*graph.Test, a, b *graph.Test) bool {
	return len(cases) == 2 && (cases[0] == a && cases[1] == b || cases[0] == b && cases[1] == a)
}

// sameClaim matches an unknown candidate at the other revision. The
// translate map leads from that revision to the one that reported f.
func sameClaim(f Finding, owner, path string, translate map[*graph.Test]*graph.Test) func(any) bool {
	return func(data any) bool {
		switch v := data.(type) {
		case *casePair:
			return isPair(f.cases, translate[v.a], translate[v.b])
		case *graph.Test:
			return len(f.cases) == 1 && translate[v] == f.cases[0]
		case *[]*graph.Test:
			return true
		}
		return f.key == digest(f.Rule.ID, owner, bindingKey(data, Finding{Rule: f.Rule, Evidence: evidence(data)}, path))
	}
}

type baseState int

const (
	absent baseState = iota
	existed
	undecided
	capped
)

// An unpaired finding cannot establish a change if the opposite
// revision has the same binding but either input lacks a stable identity.
func uncertainInputs(f Finding, other *Group) bool {
	if other == nil {
		return false
	}
	for i := range other.Findings {
		candidate := &other.Findings[i]
		if f.key == candidate.key && (f.unkeyed || candidate.unkeyed) {
			return true
		}
	}
	return false
}

// before decides whether a finding missing from the base identities is new.
func (c *comparison) before(t *graph.Test, g *Group, f Finding) baseState {
	if f.Rule.Scope == "change" || g.AmbiguousBase {
		return absent
	}
	if len(f.cases) == 0 {
		prev := c.prior[t]
		if prev == nil || prev.Skipped {
			return absent
		}
		if c.unreadable(prev, t) {
			return undecided
		}
		state := c.was.absence(c.plan, f.Rule, prev, sameClaim(f, g.ID, prev.Path, c.later))
		if state == absent && uncertainInputs(f, c.was.groups[prev]) {
			return undecided
		}
		return state
	}
	added := 0
	for _, member := range f.cases {
		if c.prior[member] != nil {
			continue
		}
		if group := c.now.groups[member]; group == nil || group.Change != "added" {
			return undecided
		}
		added++
	}
	if added == len(f.cases) || added > 0 && !f.whole {
		return absent
	}
	compared := map[*graph.Test]bool{}
	for _, member := range f.cases {
		prev := c.prior[member]
		if prev == nil || prev.Skipped {
			continue
		}
		peers := c.was.related(f.Rule.Scope, prev)
		if len(peers) < 2 || compared[peers[0]] {
			continue
		}
		compared[peers[0]] = true
		if f.whole && slices.Contains(c.wholeClaims[f.Rule.ID], prev) {
			return existed
		}
		if c.unreadable(prev, member) {
			return undecided
		}
		if state := c.was.absence(c.plan, f.Rule, prev, sameClaim(f, "", prev.Path, c.later)); state != absent {
			return state
		}
	}
	return absent
}

func (c *comparison) unreadable(prev, t *graph.Test) bool {
	return c.was.snapshot.bad[prev.Path] || c.now.snapshot.bad[t.Path]
}

// gone reports whether a base finding was removed rather than hidden by an
// unresolved, ambiguous or partially evaluated current declaration.
func (c *comparison) gone(t *graph.Test, g *Group, f Finding, current []Finding) bool {
	if t.Incomplete() || uncertainInputs(f, g) {
		return false
	}
	if len(f.cases) == 0 {
		return t.Skipped || c.now.absence(c.plan, f.Rule, t, sameClaim(f, g.ID, t.Path, c.prior)) == absent
	}
	compared := map[*graph.Test]bool{}
	for _, member := range f.cases {
		next := c.later[member]
		if next == nil {
			if c.present[pairKey(member)] {
				return false
			}
			continue
		}
		if next.Incomplete() {
			return false
		}
		peers := c.now.related(f.Rule.Scope, next)
		if next.Skipped || len(peers) < 2 || compared[peers[0]] {
			continue
		}
		compared[peers[0]] = true
		if f.whole && slices.ContainsFunc(current, func(x Finding) bool {
			return x.whole && x.Rule.ID == f.Rule.ID && slices.Contains(x.cases, next)
		}) {
			return false
		}
		if c.now.absence(c.plan, f.Rule, next, sameClaim(f, "", next.Path, c.prior)) != absent {
			return false
		}
	}
	return true
}

// compareBase evaluates the base declarations behind the selected tests and
// separates new, existing and undecided findings.
func (r *Report) compareBase(p *query.Plan, o Options, now *revisionFile, old *snapshot, previous []*graph.Test, paired map[*graph.Test]*graph.Test, selected []selectedTest, ids *identities) {
	scratch := &Report{Run: Run{Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}}}
	defer func() {
		for _, e := range scratch.Run.Errors {
			r.Run.Errors = append(r.Run.Errors, Unanalyzed{Path: e.Path, Reason: inBase + e.Reason})
		}
	}()
	was := fileAt(scratch, old, previous, map[*graph.Test]*Group{})
	c := &comparison{plan: p, now: now, was: was, prior: paired, later: map[*graph.Test]*graph.Test{}, present: map[string]bool{}, wholeClaims: map[string][]*graph.Test{}}
	wasIDs := identify(previous, ids.path)
	for _, t := range now.tests {
		c.present[pairKey(t)] = true
		if prev := paired[t]; prev != nil {
			c.later[prev] = t
			wasIDs.tests[prev] = ids.tests[t]
		}
	}
	var evaluated []selectedTest
	for _, item := range selected {
		t, prev, g := item.test, item.prev, item.group
		if prev == nil || prev.Skipped || c.unreadable(prev, t) {
			continue
		}
		group := &Group{ID: g.ID, Test: g.Test, Language: prev.Lang, Declaration: prev.Span}
		scratch.guarded("evaluating the test", func() {
			if g.Change != sibling {
				a := was.arena()
				for _, roots := range was.roots(a, "test", prev) {
					scratch.collect(group, a, p.Eval("test", roots, a.fact))
				}
			}
		}, prev)
		was.groups[prev] = group
		evaluated = append(evaluated, item)
	}
	// A claim about a whole family may surface through an added case alone, so
	// evaluate its base family even when no existing member was selected.
	families, rows := c.comparable(selected)
	represent(was, families, rows)
	scratch.compareFamilies(p, wasIDs, families, was.groups)
	scratch.compareRows(p, wasIDs, rows, was.groups)

	unmatched := map[string]bool{}
	for t, g := range was.groups {
		assignFindingOrdinals(t, g.Findings)
		for _, f := range g.Findings {
			unmatched[f.occurrence] = true
			if f.whole {
				c.wholeClaims[f.Rule.ID] = append(c.wholeClaims[f.Rule.ID], f.cases...)
			}
		}
	}
	var current []Finding
	for _, item := range selected {
		numbered := slices.Clone(item.group.Findings)
		assignFindingOrdinals(item.test, numbered)
		for _, f := range numbered {
			if unmatched[f.occurrence] {
				delete(unmatched, f.occurrence)
				r.baseFindingIDs[f.ID] = true
				continue
			}
			switch state := c.before(item.test, item.group, f); state {
			case existed:
				r.baseFindingIDs[f.ID] = true
			case undecided, capped:
				r.unprovenNew[f.ID] = true
				if _, ack := o.Acknowledgements[f.ID]; state == capped && !ack && item.group.gates(&f.Rule) && len(f.Assumed) == 0 {
					r.Run.GateCut = true
				}
				if f.Rule.Gate {
					// The gate is about to pass something it could not judge.
					r.Run.Warnings = append(r.Run.Warnings, fmt.Sprintf("%s:%d: %s: base comparison incomplete", f.Span.Path, f.Span.Line, f.Rule.ID))
				}
			}
		}
		current = append(current, numbered...)
	}
	for _, item := range evaluated {
		for _, f := range was.groups[item.prev].Findings {
			if !unmatched[f.occurrence] || len(o.Rules) != 0 && !slices.Contains(o.Rules, f.Rule.ID) || levels[f.Rule.Severity] < levels[o.Severity] {
				continue
			}
			if c.gone(item.test, item.group, f, current) {
				r.Resolved = append(r.Resolved, ResolvedFinding{ID: f.ID, RuleID: f.Rule.ID, Title: f.Rule.Title, Claim: f.Rule.Claim, Test: item.group.Test, Span: f.Span})
			}
		}
	}
}

// comparable selects the base families and rows that contain a predecessor
// of a case compared with a selected test.
func (c *comparison) comparable(selected []selectedTest) (map[string][]*graph.Test, []*graph.Test) {
	families := map[string][]*graph.Test{}
	spans := map[graph.Span]bool{}
	seen := map[*graph.Test]bool{}
	visit := func(t *graph.Test) {
		if t == nil || seen[t] {
			return
		}
		seen[t] = true
		if key := bucket(t); key != "" {
			families[key] = c.was.families[key]
		}
		spans[t.Span] = true
	}
	covered := map[string]bool{}
	for _, item := range selected {
		visit(item.prev)
		if key := bucket(item.test); key != "" && !covered[key] {
			covered[key] = true
			for _, t := range c.now.families[key] {
				visit(c.prior[t])
			}
		}
		for _, t := range c.now.rows[item.test.Span] {
			visit(c.prior[t])
		}
	}
	var rows []*graph.Test
	for _, t := range c.was.tests {
		if spans[t.Span] && len(t.Parameters) > 0 {
			rows = append(rows, t)
		}
	}
	return families, rows
}

// represent gives every compared base family and table a group to report to.
func represent(f *revisionFile, families map[string][]*graph.Test, rows []*graph.Test) {
	ensure := func(tests []*graph.Test) {
		if len(tests) > 0 && !slices.ContainsFunc(tests, func(t *graph.Test) bool { return f.groups[t] != nil }) {
			f.groups[tests[0]] = &Group{Test: tests[0].Name, Declaration: tests[0].Span}
		}
	}
	for _, tests := range families {
		ensure(tests)
	}
	for _, t := range rows {
		ensure(f.rows[t.Span])
	}
}
