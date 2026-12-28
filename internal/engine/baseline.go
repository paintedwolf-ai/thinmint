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
	calls    map[string]map[graph.Span]string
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

// A single entry call can produce many checks, or hide checks at any
// helper depth. Count source sites, not visits or findings.
func helperSites(t *graph.Test) map[graph.Span]bool {
	sites := make(map[graph.Span]bool)
	for _, check := range t.Checks {
		if check.CallSite != check.Span {
			sites[check.CallSite] = false
		}
	}
	for _, u := range t.Unknowns {
		if u.MayCheck && u.Call != nil {
			site := u.Call.Span
			if u.Via != nil {
				site = *u.Via
			}
			sites[site] = true
		}
	}
	return sites
}

// Edited callers need syntax only at observed sites. Share the result
// across rows and leave overlapping calls open instead of repeatedly
// hashing nested subtrees.
func (f *revisionFile) callKeys(path string) map[graph.Span]string {
	if f.calls == nil {
		f.calls = make(map[string]map[graph.Span]string)
	}
	if keys, ok := f.calls[path]; ok {
		return keys
	}
	keys := make(map[graph.Span]string)
	f.calls[path] = keys
	root := f.snapshot.index.Root(path)
	if !root.Valid() {
		return keys
	}
	for _, t := range f.tests {
		if t.Path == path {
			for site := range helperSites(t) {
				keys[site] = ""
			}
		}
	}
	end := 0
	for _, n := range root.Tree().Preorder() {
		if n.Kind() != syntax.Call {
			continue
		}
		s := n.Span()
		at := graph.Span{Path: path, Line: s.Line, Column: s.Column, Start: s.Start, End: s.End}
		if _, need := keys[at]; !need {
			continue
		}
		if s.Start < end || s.End <= s.Start {
			keys[at] = ""
			continue
		}
		keys[at] = lifecycle.SyntaxHash(n)
		end = s.End
	}
	return keys
}

// Reach describes checks on values already in the test. Even a call with
// no arguments can contain checks of its own that we could not see.
func (c *comparison) hiddenChecks(prev, t *graph.Test) map[graph.Span]bool {
	if !slices.ContainsFunc(prev.Unknowns, func(u *graph.Unknown) bool { return u.MayCheck && u.Call != nil }) {
		return map[graph.Span]bool{}
	}
	before, after := helperSites(prev), helperSites(t)
	if hash := c.was.snapshot.files[prev.Path]; hash != "" && hash == c.now.snapshot.files[t.Path] {
		for at := range after {
			old := at
			old.Path = prev.Path
			after[at] = at.Path != t.Path || before[old]
		}
		return after
	}

	// A surviving invocation can account for its own gap. If it was
	// rewritten or one of several identical sites disappeared, unmatched
	// calls might be the missing invocation. Never pair them by order.
	left, right := c.was.callKeys(prev.Path), c.now.callKeys(t.Path)
	type count struct {
		before, after int
		hidden        bool
	}
	counts := map[string]count{}
	for at, hidden := range before {
		n := counts[left[at]]
		n.before++
		n.hidden = n.hidden || hidden
		counts[left[at]] = n
	}
	for at := range after {
		n := counts[right[at]]
		n.after++
		counts[right[at]] = n
	}
	open := false
	for key, n := range counts {
		if n.hidden && (key == "" || n.before > n.after) {
			open = true
		}
	}
	for at := range after {
		key := right[at]
		n := counts[key]
		after[at] = key == "" || n.hidden || open && n.before == 0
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
	if state == absent && (uncertainInputs(f, c.was.groups[prev]) || f.helperSite != nil && hidden[*f.helperSite]) {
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
