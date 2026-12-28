package engine

import (
	"fmt"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/display"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// revisionFile is one file at one revision, ready for rule evaluation.
type revisionFile struct {
	snapshot *snapshot
	tests    []*graph.Test
	groups   map[*graph.Test]*Group
	report   *Report // of this revision
	calls    map[string]*callSyntax
}

func fileAt(r *Report, s *snapshot, tests []*graph.Test, groups map[*graph.Test]*Group) *revisionFile {
	return &revisionFile{report: r, snapshot: s, tests: tests, groups: groups}
}

func (f *revisionFile) arena() *arena {
	a := newArena()
	a.fileTests = f.tests
	return a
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
	a := f.arena()
	roots := fields{"test": a.wrap(t)}
	result, err := p.EvalRule(rule.ID, rule.Scope, roots, a.fact)
	if slices.ContainsFunc(result.Cuts, func(c query.Cut) bool { return c.Limit.OmitsAnswers() }) {
		return capped
	}
	if err != nil || a.observationLimit || a.sliceLimit {
		return undecided
	}
	if result.Unknown == 0 {
		return absent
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
	return absent
}

// comparison pairs one file's current declarations with the base revision.
type comparison struct {
	plan     *query.Plan
	now, was *revisionFile
	prior    map[*graph.Test]*graph.Test
}

func sameClaim(f Finding, owner, path string) func(any) bool {
	return func(data any) bool {
		return f.key == digest(f.Rule.ID, owner, bindingKey(data, Finding{Rule: f.Rule, Evidence: evidence(data)}, path))
	}
}

type baseState int

const (
	absent baseState = iota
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

// Count sites, not the number of checks, paths or visits through them.
func helperSites(t *graph.Test) map[graph.Span]bool {
	sites := make(map[graph.Span]bool)
	for _, check := range t.Checks {
		for v := check.CallSite; v != nil; v = v.Caller {
			sites[v.Span] = false
		}
	}
	for _, u := range t.Unknowns {
		if u.MayCheck && u.Call != nil {
			sites[u.Call.Span] = true
		}
	}
	return sites
}

type callSyntax struct {
	sites   map[graph.Span]string
	indexed bool
}

// Share syntax across rows and leave overlapping calls open instead of
// repeatedly hashing nested subtrees. Only index sites observed in tests.
func (f *revisionFile) callSyntax(at graph.Span) string {
	if f.calls == nil {
		f.calls = make(map[string]*callSyntax)
		for _, t := range f.tests {
			for site := range helperSites(t) {
				if f.calls[site.Path] == nil {
					f.calls[site.Path] = &callSyntax{sites: make(map[graph.Span]string)}
				}
				f.calls[site.Path].sites[site] = ""
			}
		}
	}
	entry := f.calls[at.Path]
	if entry == nil {
		return ""
	}
	keys := entry.sites
	if entry.indexed {
		return keys[at]
	}
	entry.indexed = true
	root := f.snapshot.index.Root(at.Path)
	if !root.Valid() {
		return ""
	}
	end := 0
	for _, n := range root.Tree().Preorder() {
		if n.Kind() != syntax.Call {
			continue
		}
		s := n.Span()
		site := graph.Span{Path: at.Path, Line: s.Line, Column: s.Column, Start: s.Start, End: s.End}
		if _, need := keys[site]; !need {
			continue
		}
		if s.Start < end || s.End <= s.Start {
			keys[site] = ""
			continue
		}
		keys[site] = lifecycle.SyntaxHash(n)
		end = s.End
	}
	return keys[at]
}

// Reach describes checks on values already in the test. Even a call with
// no arguments can contain checks of its own that we could not see.
func (c *comparison) hiddenChecks(prev, t *graph.Test) map[graph.Span]bool {
	if !slices.ContainsFunc(prev.Unknowns, func(u *graph.Unknown) bool { return u.MayCheck && u.Call != nil }) {
		return map[graph.Span]bool{}
	}
	type callKey struct {
		path, syntax string
		start, end   int
	}
	key := func(f *revisionFile, site graph.Span) callKey {
		from, to := site.Path, site.Path
		if f == c.was && from == prev.Path || f == c.now && to == t.Path {
			from, to = prev.Path, t.Path
		}
		if hash := c.was.snapshot.files[from]; hash != "" && hash == c.now.snapshot.files[to] && site.End > site.Start {
			return callKey{path: from, start: site.Start, end: site.End}
		}
		if syntax := f.callSyntax(site); syntax != "" {
			return callKey{path: from, syntax: syntax}
		}
		return callKey{}
	}
	before, after := helperSites(prev), helperSites(t)
	// If a gap disappeared, an unmatched call could be its rewritten
	// form. Never pair duplicate calls by their order in the file.
	type count struct {
		before, after int
		hidden        bool
	}
	counts := map[callKey]count{}
	for at, hidden := range before {
		k := key(c.was, at)
		n := counts[k]
		n.before++
		n.hidden = n.hidden || hidden
		counts[k] = n
	}
	for at := range after {
		k := key(c.now, at)
		n := counts[k]
		n.after++
		counts[k] = n
	}
	open := false
	for k, n := range counts {
		if n.hidden && (k.path == "" || n.before > n.after) {
			open = true
		}
	}
	for at := range after {
		k := key(c.now, at)
		n := counts[k]
		after[at] = k.path == "" || n.hidden || open && n.before == 0
	}
	return after
}

// before decides whether a finding missing from the base identities is new.
func (c *comparison) before(t *graph.Test, g *Group, f Finding, hidden map[graph.Span]bool) baseState {
	if f.Rule.Scope == "change" || g.AmbiguousBase {
		return absent
	}
	prev := c.prior[t]
	if prev == nil || prev.Skipped {
		return absent
	}
	if c.unreadable(prev, t) {
		return undecided
	}
	state := c.was.absence(c.plan, f.Rule, prev, sameClaim(f, g.ID, prev.Path))
	for v := f.helperSite; state == absent && v != nil; v = v.Caller {
		if hidden[v.Span] {
			return undecided
		}
	}
	if state == absent && uncertainInputs(f, c.was.groups[prev]) {
		return undecided
	}
	return state
}

func (c *comparison) unreadable(prev, t *graph.Test) bool {
	return c.was.snapshot.bad[prev.Path] || c.now.snapshot.bad[t.Path]
}

// gone reports whether a base finding was removed rather than hidden by an
// unresolved, ambiguous or partially evaluated current declaration.
func (c *comparison) gone(t *graph.Test, g *Group, f Finding) bool {
	if t.Incomplete() || uncertainInputs(f, g) {
		return false
	}
	return t.Skipped || c.now.absence(c.plan, f.Rule, t, sameClaim(f, g.ID, t.Path)) == absent
}

// compareBase evaluates the base declarations behind the selected tests and
// separates new, existing and undecided findings.
func (r *Report) compareBase(p *query.Plan, o Options, now *revisionFile, old *snapshot, previous []*graph.Test, paired map[*graph.Test]*graph.Test, selected []selectedTest) {
	scratch := &Report{Run: Run{Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}}}
	defer func() {
		for _, e := range scratch.Run.Errors {
			r.Run.Errors = append(r.Run.Errors, Unanalyzed{Path: e.Path, Reason: inBase + e.Reason})
		}
	}()
	was := fileAt(scratch, old, previous, map[*graph.Test]*Group{})
	c := &comparison{plan: p, now: now, was: was, prior: paired}
	var evaluated []selectedTest
	for _, item := range selected {
		t, prev, g := item.test, item.prev, item.group
		if prev == nil || prev.Skipped || c.unreadable(prev, t) {
			continue
		}
		group := &Group{ID: g.ID, Test: g.Test, Language: prev.Lang, Declaration: prev.Span}
		scratch.guarded("evaluating the test", func() {
			a := was.arena()
			scratch.collect(group, a, p.Eval("test", fields{"test": a.wrap(prev)}, a.fact))
		}, prev)
		was.groups[prev] = group
		evaluated = append(evaluated, item)
	}
	unmatched := map[string]bool{}
	for t, g := range was.groups {
		assignFindingOrdinals(t.DeclarationHash, g.Findings)
		for _, f := range g.Findings {
			unmatched[f.occurrence] = true

		}
	}

	for _, item := range selected {
		numbered := slices.Clone(item.group.Findings)
		for i := range item.group.Findings {
			item.group.Findings[i].helperSite = nil
		}
		assignFindingOrdinals(item.test.DeclarationHash, numbered)
		var hidden map[graph.Span]bool
		for _, f := range numbered {
			if unmatched[f.occurrence] {
				delete(unmatched, f.occurrence)
				r.baseFindingIDs[f.ID] = true
				continue
			}
			if hidden == nil && f.helperSite != nil && item.prev != nil {
				hidden = c.hiddenChecks(item.prev, item.test)
			}
			switch state := c.before(item.test, item.group, f, hidden); state {
			case undecided, capped:
				r.unprovenNew[f.ID] = true
				if _, ack := o.Acknowledgements[f.ID]; state == capped && !ack && item.group.gates(&f.Rule) && len(f.Assumed) == 0 {
					r.Run.GateCuts = append(r.Run.GateCuts, Notice{f.Span.Path, f.Span.Line, f.Rule.ID, "base comparison capped"})
				} else if f.Rule.Gate {
					r.Run.Warnings = append(r.Run.Warnings, fmt.Sprintf("%s:%d: %s: base comparison incomplete", display.Path(f.Span.Path), f.Span.Line, f.Rule.ID))
				}
			}
		}

	}
	for _, item := range evaluated {
		for _, f := range was.groups[item.prev].Findings {
			if !unmatched[f.occurrence] || len(o.Rules) != 0 && !slices.Contains(o.Rules, f.Rule.ID) || levels[f.Rule.Severity] < levels[o.Severity] {
				continue
			}
			if c.gone(item.test, item.group, f) {
				r.Resolved = append(r.Resolved, ResolvedFinding{ID: f.ID, RuleID: f.Rule.ID, Title: f.Rule.Title, Claim: f.Rule.Claim, Test: item.group.Test, Span: f.Span})
			}
		}
	}
}
